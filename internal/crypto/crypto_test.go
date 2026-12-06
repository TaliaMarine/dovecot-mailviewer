package crypto

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustKey(t *testing.T) Key {
	t.Helper()
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestRoundTrip(t *testing.T) {
	kr := NewKeyring(mustKey(t))
	dek, wrapped, err := kr.NewDEK(7)
	if err != nil {
		t.Fatal(err)
	}
	pw := []byte("correct horse battery staple")
	sealed, err := kr.Seal(dek, 7, "imap-password", pw)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, pw) || bytes.Contains(wrapped, dek.b[:]) {
		t.Fatal("plaintext or raw key found in sealed output")
	}
	dek2, err := kr.UnwrapDEK(7, wrapped)
	if err != nil {
		t.Fatal(err)
	}
	got, err := kr.Open(dek2, 7, "imap-password", sealed)
	if err != nil || !bytes.Equal(got, pw) {
		t.Fatalf("round trip failed: %q, %v", got, err)
	}
}

func TestBindingToUserPurposeAndKey(t *testing.T) {
	kr := NewKeyring(mustKey(t))
	dek, wrapped, _ := kr.NewDEK(1)
	sealed, _ := kr.Seal(dek, 1, "imap-password", []byte("secret"))

	if _, err := kr.Open(dek, 2, "imap-password", sealed); !errors.Is(err, ErrDecrypt) {
		t.Error("a value sealed for user 1 opened as user 2")
	}
	if _, err := kr.Open(dek, 1, "refresh-token", sealed); !errors.Is(err, ErrDecrypt) {
		t.Error("a value sealed for one purpose opened for another")
	}
	if _, err := kr.UnwrapDEK(2, wrapped); !errors.Is(err, ErrDecrypt) {
		t.Error("user 1's wrapped DEK unwrapped as user 2")
	}
	if _, err := NewKeyring(mustKey(t)).UnwrapDEK(1, wrapped); !errors.Is(err, ErrDecrypt) {
		t.Error("a wrapped DEK opened with a different master key")
	}
	other, _ := NewKey()
	if _, err := kr.Open(other, 1, "imap-password", sealed); !errors.Is(err, ErrDecrypt) {
		t.Error("opened with the wrong data key")
	}
}

func TestTamperingAndTruncationAreRejected(t *testing.T) {
	kr := NewKeyring(mustKey(t))
	dek, _, _ := kr.NewDEK(1)
	sealed, _ := kr.Seal(dek, 1, "p", []byte("secret value"))
	for i := range sealed {
		bad := bytes.Clone(sealed)
		bad[i] ^= 0x01
		if _, err := kr.Open(dek, 1, "p", bad); err == nil {
			t.Fatalf("flipping byte %d went unnoticed", i)
		}
	}
	for n := 0; n < len(sealed); n++ {
		if _, err := kr.Open(dek, 1, "p", sealed[:n]); err == nil {
			t.Fatalf("a value truncated to %d bytes opened", n)
		}
	}
}

func TestEveryValueGetsAFreshNonce(t *testing.T) {
	kr := NewKeyring(mustKey(t))
	dek, _, _ := kr.NewDEK(1)
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		s, _ := kr.Seal(dek, 1, "p", []byte("same plaintext"))
		n := string(s[5:headerLen])
		if seen[n] {
			t.Fatal("nonce reused")
		}
		seen[n] = true
	}
}

func TestParseKeyFormats(t *testing.T) {
	k := mustKey(t)
	for name, in := range map[string]string{
		"base64":            k.Encoded(),
		"base64 + newline":  k.Encoded() + "\n",
		"hex":               fmt.Sprintf("%x", k.b[:]),
		"hex upper":         strings.ToUpper(fmt.Sprintf("%x", k.b[:])),
		"base64 no padding": strings.TrimRight(k.Encoded(), "="),
	} {
		got, err := ParseKey(in)
		if err != nil || got != k {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, in := range map[string]string{
		"empty": "", "short": "abcd", "not base64": strings.Repeat("!", 44),
		"31 bytes": base64.StdEncoding.EncodeToString(make([]byte, 31)),
		"33 bytes": base64.StdEncoding.EncodeToString(make([]byte, 33)),
		"16 bytes": fmt.Sprintf("%x", make([]byte, 16)),
	} {
		if _, err := ParseKey(in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestKeyNeverPrints(t *testing.T) {
	k := mustKey(t)
	for _, s := range []string{fmt.Sprint(k), fmt.Sprintf("%v %+v %#v %s", k, k, k, k)} {
		if strings.Contains(s, k.Encoded()) || strings.Contains(s, fmt.Sprintf("%x", k.b[:4])) {
			t.Fatalf("key leaked in formatted output: %s", s)
		}
	}
}

func TestLoadKeyFile(t *testing.T) {
	dir := t.TempDir()
	k := mustKey(t)
	p := filepath.Join(dir, "master.key")
	if err := os.WriteFile(p, []byte(k.Encoded()+"\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadKeyFile(p); err != nil || got != k {
		t.Fatalf("load: %v", err)
	}
	if _, err := LoadKeyFile(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing file was accepted")
	}
	w := filepath.Join(dir, "writable")
	_ = os.WriteFile(w, []byte(k.Encoded()), 0o600)
	_ = os.Chmod(w, 0o666)
	if _, err := LoadKeyFile(w); err == nil {
		t.Error("a world-writable key file was accepted")
	}
	bad := filepath.Join(dir, "bad")
	_ = os.WriteFile(bad, []byte("not a key"), 0o400)
	if _, err := LoadKeyFile(bad); err == nil || strings.Contains(err.Error(), "not a key") {
		t.Errorf("a bad key file must be rejected without echoing its content: %v", err)
	}
}

func TestKeyIDTracksTheKey(t *testing.T) {
	a, b := mustKey(t), mustKey(t)
	s, _ := seal(a, []byte("x"), nil)
	if id, ok := KeyIDOf(s); !ok || id != a.ID() || id == b.ID() {
		t.Fatal("key id does not identify the sealing key")
	}
}

func TestMasterSealIsBoundToItsPurpose(t *testing.T) {
	kr := NewKeyring(mustKey(t))
	s, err := kr.SealMaster("login", []byte("state"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := kr.OpenMaster("login", s); err != nil || string(got) != "state" {
		t.Fatalf("round trip: %q %v", got, err)
	}
	if _, err := kr.OpenMaster("other", s); !errors.Is(err, ErrDecrypt) {
		t.Error("opened for a different purpose")
	}
	if _, err := NewKeyring(mustKey(t)).OpenMaster("login", s); !errors.Is(err, ErrDecrypt) {
		t.Error("opened with a different master key")
	}
	dek, _, _ := kr.NewDEK(0)
	if _, err := kr.Open(dek, 0, "master:login", s); err == nil {
		t.Error("a master-sealed value opened as a user value")
	}
}

func TestAKeyringWithPreviousKeysOpensOldValuesAndSealsOnlyWithThePrimary(t *testing.T) {
	oldK, newK := mustKey(t), mustKey(t)
	before := NewKeyring(oldK)
	dek, wrapped, _ := before.NewDEK(5)
	cookie, _ := before.SealMaster("login", []byte("state"))
	pw, _ := before.Seal(dek, 5, "imap-password", []byte("hunter2"))

	during, err := NewKeyringWithPrevious(newK, oldK)
	if err != nil {
		t.Fatal(err)
	}
	// Old values still open.
	got, err := during.UnwrapDEK(5, wrapped)
	if err != nil || got != dek {
		t.Fatalf("old wrapped key: %v", err)
	}
	if b, err := during.OpenMaster("login", cookie); err != nil || string(b) != "state" {
		t.Fatalf("old cookie: %q %v", b, err)
	}
	if b, err := during.Open(got, 5, "imap-password", pw); err != nil || string(b) != "hunter2" {
		t.Fatalf("old password: %q %v", b, err)
	}
	// New values are sealed with the primary key only, so the old key alone can no longer open them.
	_, freshWrapped, _ := during.NewDEK(6)
	freshCookie, _ := during.SealMaster("login", []byte("x"))
	for name, v := range map[string][]byte{"wrapped key": freshWrapped, "cookie": freshCookie} {
		if id, _ := KeyIDOf(v); id != newK.ID() {
			t.Errorf("a new %s was sealed under the previous key", name)
		}
	}
	if _, err := before.UnwrapDEK(6, freshWrapped); !errors.Is(err, ErrDecrypt) {
		t.Error("the old key opened a value sealed after the rotation began")
	}
	// A key nobody gave us does not open anything, and says nothing about why.
	if _, err := NewKeyring(mustKey(t)).UnwrapDEK(5, wrapped); !errors.Is(err, ErrDecrypt) {
		t.Error("a stranger's key opened a wrapped key")
	}
}

func TestRewrapMovesADataKeyToThePrimaryKeyWithoutChangingIt(t *testing.T) {
	oldK, newK := mustKey(t), mustKey(t)
	old := NewKeyring(oldK)
	dek, wrapped, _ := old.NewDEK(9)
	secret, _ := old.Seal(dek, 9, "imap-password", []byte("hunter2"))

	kr, _ := NewKeyringWithPrevious(newK, oldK)
	out, changed, err := kr.Rewrap(9, wrapped)
	if err != nil || !changed {
		t.Fatalf("rewrap: %v changed=%v", err, changed)
	}
	if id, _ := KeyIDOf(out); id != newK.ID() {
		t.Fatal("the rewrapped key is not under the primary key")
	}
	// Only the new key is needed now, and what was sealed under the data key still opens.
	only := NewKeyring(newK)
	got, err := only.UnwrapDEK(9, out)
	if err != nil || got != dek {
		t.Fatalf("after rotation: %v", err)
	}
	if b, err := only.Open(got, 9, "imap-password", secret); err != nil || string(b) != "hunter2" {
		t.Fatalf("a secret sealed under the data key was lost: %q %v", b, err)
	}
	// Already current: untouched, byte for byte. Rewrapping twice does not churn the stored value.
	again, changed, err := kr.Rewrap(9, out)
	if err != nil || changed || string(again) != string(out) {
		t.Errorf("a current key was rewrapped: changed=%v %v", changed, err)
	}
	// Bound to its owner: user 10 cannot have user 9's wrapped key rewrapped into something that opens.
	if _, _, err := kr.Rewrap(10, wrapped); !errors.Is(err, ErrDecrypt) {
		t.Errorf("rewrapped another user's key: %v", err)
	}
	// Garbage and unknown keys fail without changing anything.
	if _, _, err := kr.Rewrap(9, []byte("short")); !errors.Is(err, ErrDecrypt) {
		t.Error("garbage was rewrapped")
	}
	third := NewKeyring(mustKey(t))
	_, w3, _ := third.NewDEK(9)
	if _, _, err := kr.Rewrap(9, w3); !errors.Is(err, ErrDecrypt) {
		t.Error("a value sealed under an unknown key was rewrapped")
	}
}

// collidingKeys finds two different keys with the same 4-byte id by birthday search (about 80,000 tries).
func collidingKeys(t *testing.T) (Key, Key) {
	t.Helper()
	seen := map[[4]byte]Key{}
	for range 1 << 20 {
		k := mustKey(t)
		if other, ok := seen[k.ID()]; ok && other != k {
			return other, k
		}
		seen[k.ID()] = k
	}
	t.Fatal("no id collision found")
	return Key{}, Key{}
}

func TestKeysThatCannotBeToldApartAreRefused(t *testing.T) {
	a := mustKey(t)
	if _, err := NewKeyringWithPrevious(a, a); err != nil {
		t.Errorf("the primary key listed as previous should be ignored: %v", err)
	}
	b := mustKey(t)
	kr, err := NewKeyringWithPrevious(a, b, b)
	if err != nil || len(kr.prev) != 1 {
		t.Errorf("a duplicate previous key: %v %d", err, len(kr.prev))
	}
	// Two different keys with one id: a value could not say which sealed it, so refuse instead of choosing.
	c1, c2 := collidingKeys(t)
	if _, err := NewKeyringWithPrevious(a, c1, c2); err == nil {
		t.Error("two previous keys with one id were accepted")
	}
	if _, err := NewKeyringWithPrevious(c1, c2); err == nil {
		t.Error("a previous key with the primary key's id was accepted")
	}
}

func TestKnowsTellsOldFromCurrentFromStrangers(t *testing.T) {
	oldK, newK := mustKey(t), mustKey(t)
	kr, _ := NewKeyringWithPrevious(newK, oldK)
	_, wOld, _ := NewKeyring(oldK).NewDEK(1)
	_, wNew, _ := NewKeyring(newK).NewDEK(1)
	_, wOther, _ := NewKeyring(mustKey(t)).NewDEK(1)
	for name, c := range map[string]struct {
		v              []byte
		known, primary bool
	}{
		"previous": {wOld, true, false}, "primary": {wNew, true, true}, "stranger": {wOther, false, false}, "garbage": {[]byte("x"), false, false},
	} {
		if k, p := kr.Knows(c.v); k != c.known || p != c.primary {
			t.Errorf("%s: known=%v primary=%v", name, k, p)
		}
	}
}
