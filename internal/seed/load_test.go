package seed

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

// startIMAPS runs an in-memory IMAPS server with one user and returns its address and a CA file.
func startIMAPS(t *testing.T, login, password string) (addr, caFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	caFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}

	mem := imapmemserver.New()
	u := imapmemserver.NewUser(login, password)
	if err := u.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	mem.AddUser(u)
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps: imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}},
	})
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "localhost:" + strings.Split(ln.Addr().String(), ":")[1], caFile
}

func TestLoadKeepsDatesFlagsAndFolders(t *testing.T) {
	addr, ca := startIMAPS(t, "alice@franking.test", "pw")
	cfg := Config{Addr: addr, CAFile: ca, Domain: "franking.test", Seed: 42}
	if err := Load(t.Context(), cfg, []Target{{User: "alice", Count: 120, Password: "pw"}}); err != nil {
		t.Fatal(err)
	}

	want := map[string]int{}
	var oldest, newest time.Time
	wantUnseen := 0
	if err := Generate(Options{Seed: 42, User: "alice", Domain: "franking.test", Count: 120}, func(m Message) error {
		want[m.Folder]++
		if oldest.IsZero() || m.Date.Before(oldest) {
			oldest = m.Date
		}
		if m.Date.After(newest) {
			newest = m.Date
		}
		if !strings.Contains(strings.Join(m.Flags, ","), `\Seen`) && m.Folder == "INBOX" {
			wantUnseen++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	tc, _ := tlsConfig(cfg)
	c, err := imapclient.DialTLS(addr, &imapclient.Options{TLSConfig: tc})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Login("alice@franking.test", "pw").Wait(); err != nil {
		t.Fatal(err)
	}
	for folder, n := range want {
		sel, err := c.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			t.Fatalf("select %s: %v", folder, err)
		}
		if int(sel.NumMessages) != n {
			t.Errorf("%s holds %d messages, want %d", folder, sel.NumMessages, n)
		}
	}

	if _, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		t.Fatal(err)
	}
	var everything imap.SeqSet
	everything.AddRange(1, 0) // 1:*
	all, err := c.Fetch(everything, &imap.FetchOptions{InternalDate: true, Flags: true}).Collect()
	if err != nil {
		t.Fatal(err)
	}
	var unseen int
	var first, last time.Time
	for i, m := range all {
		seen := false
		for _, f := range m.Flags {
			if f == imap.FlagSeen {
				seen = true
			}
		}
		if !seen {
			unseen++
		}
		if i == 0 {
			first = m.InternalDate
		}
		last = m.InternalDate
	}
	if unseen != wantUnseen {
		t.Errorf("INBOX has %d unseen, want %d", unseen, wantUnseen)
	}
	// The original dates are INTERNALDATE, not the delivery time: the oldest message is years old.
	if time.Since(first) < 365*24*time.Hour || first.After(last) {
		t.Errorf("INTERNALDATE not preserved: first %s, last %s", first, last)
	}
	if time.Since(oldest) < 5*365*24*time.Hour {
		t.Errorf("test corpus does not span years: %s .. %s", oldest, newest)
	}
}

func TestLoadRefusesANonEmptyMailboxUnlessForced(t *testing.T) {
	addr, ca := startIMAPS(t, "alice@franking.test", "pw")
	cfg := Config{Addr: addr, CAFile: ca, Domain: "franking.test", Seed: 1}
	target := []Target{{User: "alice", Count: 30, Password: "pw"}}
	if err := Load(t.Context(), cfg, target); err != nil {
		t.Fatal(err)
	}
	err := Load(t.Context(), cfg, target)
	if err == nil || !strings.Contains(err.Error(), "already has 30 messages") {
		t.Fatalf("a second load must be refused with the message count, got %v", err)
	}
	cfg.Force = true
	if err := Load(t.Context(), cfg, target); err != nil {
		t.Fatalf("-force should allow it: %v", err)
	}
}

func TestLoadReportsWrongPasswordAndUntrustedCertificate(t *testing.T) {
	addr, ca := startIMAPS(t, "alice@franking.test", "pw")
	base := Config{Addr: addr, CAFile: ca, Domain: "franking.test"}
	if err := Load(t.Context(), base, []Target{{User: "alice", Count: 5, Password: "wrong"}}); err == nil || !strings.Contains(err.Error(), "login as alice@franking.test") {
		t.Fatalf("want a login error naming the account, got %v", err)
	}
	noCA := base
	noCA.CAFile = ""
	if err := Load(t.Context(), noCA, []Target{{User: "alice", Count: 5, Password: "pw"}}); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("an untrusted certificate must be refused, got %v", err)
	}
}
