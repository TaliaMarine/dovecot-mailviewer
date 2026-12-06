// Package crypto implements the envelope encryption for stored secrets (02 §4, G-07a): each user has a
// random data key (DEK) that encrypts their IMAP password and refresh tokens with AES-256-GCM, and the
// DEK itself is wrapped by a master key that comes from a mounted file (FRK_MASTER_KEY_FILE).
//
// Sealed values are: version(1) | key id(4) | nonce(12) | ciphertext+tag. The key id is the first four
// bytes of SHA-256 of the key that wrapped the value. It lets `frk keys rotate` tell old values from new
// ones. Every seal binds a context string and the owner as additional authenticated data, so a value
// copied to another user or another purpose does not open.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	keyLen     = 32
	version    = 1
	nonceLen   = 12
	headerLen  = 1 + 4 + nonceLen
	minSealLen = headerLen + 16 // GCM tag
)

// ErrDecrypt is returned for any failure to open a sealed value. It never says why, so it cannot be
// used as an oracle.
var ErrDecrypt = errors.New("crypto: cannot decrypt value")

// Key is a 256-bit key. Its String method never reveals it.
type Key struct{ b [keyLen]byte }

func (Key) String() string   { return "crypto.Key(redacted)" }
func (Key) GoString() string { return "crypto.Key(redacted)" }

// ID is the short identifier stored in sealed values.
func (k Key) ID() [4]byte {
	s := sha256.Sum256(k.b[:])
	return [4]byte(s[:4])
}

// NewKey generates a random key.
func NewKey() (Key, error) {
	var k Key
	_, err := rand.Read(k.b[:])
	return k, err
}

// Encoded returns the key as base64 (for `frk keys generate`). Handle with care.
func (k Key) Encoded() string { return base64.StdEncoding.EncodeToString(k.b[:]) }

// ParseKey reads a key from text: 32 bytes as base64 (standard or URL), or as 64 hex characters.
// Surrounding whitespace is ignored, so a file written with `echo` works.
func ParseKey(s string) (Key, error) {
	s = strings.TrimSpace(s)
	var raw []byte
	var err error
	switch {
	case len(s) == 64 && isHex(s):
		raw, err = hex.DecodeString(s)
	default:
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
			if raw, err = enc.DecodeString(s); err == nil {
				break
			}
		}
	}
	if err != nil || len(raw) != keyLen {
		return Key{}, fmt.Errorf("crypto: master key must be 32 bytes as base64 or 64 hex characters")
	}
	var k Key
	copy(k.b[:], raw)
	return k, nil
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// LoadKeyFile reads a master key from a file. The file should not be readable by others.
func LoadKeyFile(path string) (Key, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return Key{}, fmt.Errorf("crypto: master key file: %w", err)
	}
	// A mounted Kubernetes Secret is 0644 by default (or 0400 with defaultMode), so only refuse files that
	// anyone on the machine can write.
	if fi.Mode().Perm()&0o002 != 0 {
		return Key{}, fmt.Errorf("crypto: master key file %s is world-writable", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Key{}, fmt.Errorf("crypto: master key file: %w", err)
	}
	return ParseKey(string(b))
}

// Keyring seals and opens values with the master key and per-user data keys.
//
// During a master-key rotation it also knows the previous keys: everything is sealed with the primary key, and a
// value sealed under a previous key still opens, because every sealed value names the key that sealed it. That is
// what lets a rotation run without downtime (`frk keys rotate`, 02 §4).
type Keyring struct {
	master Key
	prev   map[[4]byte]Key
}

// NewKeyring creates a keyring around a master key.
func NewKeyring(master Key) *Keyring { return &Keyring{master: master} }

// NewKeyringWithPrevious creates a keyring that seals with primary and can still open values sealed under the
// previous keys. A previous key equal to the primary one is ignored. Two different keys with the same 4-byte id are
// refused, since a value could not tell them apart.
func NewKeyringWithPrevious(primary Key, previous ...Key) (*Keyring, error) {
	kr := &Keyring{master: primary, prev: map[[4]byte]Key{}}
	for _, k := range previous {
		id := k.ID()
		if k == primary {
			continue
		}
		if id == primary.ID() {
			return nil, errors.New("crypto: a previous master key has the same id as the primary one")
		}
		if have, dup := kr.prev[id]; dup && have != k {
			return nil, errors.New("crypto: two previous master keys have the same id")
		}
		kr.prev[id] = k
	}
	return kr, nil
}

// PrimaryID is the id of the key everything new is sealed with.
func (kr *Keyring) PrimaryID() [4]byte { return kr.master.ID() }

// Knows reports whether a sealed value names a key this keyring has, and whether that is the primary one.
func (kr *Keyring) Knows(sealed []byte) (known, primary bool) {
	id, ok := KeyIDOf(sealed)
	if !ok {
		return false, false
	}
	if id == kr.master.ID() {
		return true, true
	}
	_, known = kr.prev[id]
	return known, false
}

// masterFor returns the master-level key that sealed a value, if the keyring has it. When it has none the primary key
// is returned, and opening fails by itself on the id check, so a stranger's value never gets a different error.
func (kr *Keyring) masterFor(sealed []byte) Key {
	if id, ok := KeyIDOf(sealed); ok && id != kr.master.ID() {
		if k, found := kr.prev[id]; found {
			return k
		}
	}
	return kr.master
}

// Rewrap re-seals a wrapped data key under the primary master key, and returns the new form. The data key itself is
// unchanged, so everything sealed under it stays valid. A key that is already under the primary key comes back as it
// was, with changed false.
func (kr *Keyring) Rewrap(userID int64, wrapped []byte) (rewrapped []byte, changed bool, err error) {
	if _, isPrimary := kr.Knows(wrapped); isPrimary {
		if _, err := kr.UnwrapDEK(userID, wrapped); err != nil {
			return nil, false, err
		}
		return wrapped, false, nil
	}
	dek, err := kr.UnwrapDEK(userID, wrapped)
	if err != nil {
		return nil, false, err
	}
	out, err := seal(kr.master, dek.b[:], aad("dek", userID))
	if err != nil {
		return nil, false, err
	}
	// Prove the new form before anyone writes it: it must open under the primary key alone, to the same data key.
	back, err := NewKeyring(kr.master).UnwrapDEK(userID, out)
	if err != nil || back != dek {
		return nil, false, ErrDecrypt
	}
	return out, true, nil
}

// NewDEK makes a fresh data key for a user and returns it with its wrapped (storable) form.
func (kr *Keyring) NewDEK(userID int64) (dek Key, wrapped []byte, err error) {
	if dek, err = NewKey(); err != nil {
		return Key{}, nil, err
	}
	wrapped, err = seal(kr.master, dek.b[:], aad("dek", userID))
	return dek, wrapped, err
}

// UnwrapDEK recovers a user's data key from its wrapped form.
func (kr *Keyring) UnwrapDEK(userID int64, wrapped []byte) (Key, error) {
	b, err := open(kr.masterFor(wrapped), wrapped, aad("dek", userID))
	if err != nil || len(b) != keyLen {
		return Key{}, ErrDecrypt
	}
	var k Key
	copy(k.b[:], b)
	return k, nil
}

// Seal encrypts plaintext under the user's data key for a purpose, e.g. "imap-password".
func (kr *Keyring) Seal(dek Key, userID int64, purpose string, plaintext []byte) ([]byte, error) {
	return seal(dek, plaintext, aad(purpose, userID))
}

// Open decrypts a value sealed with Seal under the same key, user and purpose.
func (kr *Keyring) Open(dek Key, userID int64, purpose string, sealed []byte) ([]byte, error) {
	return open(dek, sealed, aad(purpose, userID))
}

// SealMaster encrypts a value that belongs to no user, such as the state of a sign-in in progress, directly
// under the master key. It is for short-lived, stateless values (cookies), never for stored secrets.
func (kr *Keyring) SealMaster(purpose string, plaintext []byte) ([]byte, error) {
	return seal(kr.master, plaintext, aad("master:"+purpose, 0))
}

// OpenMaster is the inverse of SealMaster.
func (kr *Keyring) OpenMaster(purpose string, sealed []byte) ([]byte, error) {
	return open(kr.masterFor(sealed), sealed, aad("master:"+purpose, 0))
}

func aad(purpose string, userID int64) []byte {
	return []byte(fmt.Sprintf("frk/v1/%s/%d", purpose, userID))
}

func gcm(k Key) (cipher.AEAD, error) {
	block, err := aes.NewCipher(k.b[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func seal(k Key, plaintext, aad []byte) ([]byte, error) {
	g, err := gcm(k)
	if err != nil {
		return nil, err
	}
	out := make([]byte, headerLen, headerLen+len(plaintext)+g.Overhead())
	out[0] = version
	id := k.ID()
	copy(out[1:5], id[:])
	if _, err := rand.Read(out[5:headerLen]); err != nil {
		return nil, err
	}
	return g.Seal(out, out[5:headerLen], plaintext, aad), nil
}

func open(k Key, sealed, aad []byte) ([]byte, error) {
	if len(sealed) < minSealLen || sealed[0] != version {
		return nil, ErrDecrypt
	}
	id := k.ID()
	if subtle.ConstantTimeCompare(sealed[1:5], id[:]) != 1 {
		return nil, ErrDecrypt
	}
	g, err := gcm(k)
	if err != nil {
		return nil, ErrDecrypt
	}
	pt, err := g.Open(nil, sealed[5:headerLen], sealed[headerLen:], aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}

// KeyIDOf returns the id of the key that sealed a value, for rotation tooling.
func KeyIDOf(sealed []byte) ([4]byte, bool) {
	if len(sealed) < minSealLen || sealed[0] != version {
		return [4]byte{}, false
	}
	return [4]byte(sealed[1:5]), true
}
