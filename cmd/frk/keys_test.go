package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/storetest"
)

func writeKey(t *testing.T, dir, name string) (crypto.Key, string) {
	t.Helper()
	k, err := crypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(k.Encoded()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return k, p
}

// The rotation as an operator runs it: files, environment variables and the command, nothing else.
func TestKeyRotationAsAnOperatorRunsIt(t *testing.T) {
	url, pool := storetest.Migrated(t, "keycli")
	dir := t.TempDir()
	oldK, oldFile := writeKey(t, dir, "old.key")
	newK, newFile := writeKey(t, dir, "new.key")
	ctx := context.Background()

	old := crypto.NewKeyring(oldK)
	for i := range 3 {
		var id int64
		if err := pool.QueryRow(ctx, `insert into users (oidc_issuer, oidc_sub, role) values ('https://idp.test', $1, 'user') returning id`, string(rune('a'+i))).Scan(&id); err != nil {
			t.Fatal(err)
		}
		dek, wrapped, _ := old.NewDEK(id)
		sealed, _ := old.Seal(dek, id, "imap-password", []byte("pw"))
		if _, err := pool.Exec(ctx, `insert into user_secrets (user_id, wrapped_dek, imap_password_enc) values ($1,$2,$3)`, id, wrapped, sealed); err != nil {
			t.Fatal(err)
		}
	}

	run := func(cmd string, args ...string) (string, error) {
		var b bytes.Buffer
		err := runKeysDB(cmd, args, &b)
		return b.String(), err
	}
	env := func(primary, previous string) {
		t.Setenv("FRK_DATABASE_URL", url)
		t.Setenv("FRK_MASTER_KEY_FILE", primary)
		t.Setenv("FRK_MASTER_KEY_PREVIOUS_FILES", previous)
	}

	// 1. The app is switched to the new key, keeping the old one for opening. Everything is still under the old key.
	env(newFile, oldFile)
	out, err := run("status")
	if err != nil || !strings.Contains(out, "previous") || !strings.Contains(out, ": 3") || !strings.Contains(out, "run `frk keys rotate` before removing") {
		t.Fatalf("status before: %v\n%s", err, out)
	}
	if out, err = run("verify"); err != nil || !strings.Contains(out, "3 stored mailbox passwords and 0 database passwords opened") {
		t.Fatalf("verify during: %v\n%s", err, out)
	}
	// 2. A dry run reports and changes nothing; the real run changes everything.
	if out, err = run("rotate", "-n"); err != nil || !strings.Contains(out, "3 would be re-wrapped") {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if out, _ = run("status"); !strings.Contains(out, "previous") {
		t.Fatalf("a dry run changed something:\n%s", out)
	}
	if out, err = run("rotate"); err != nil || !strings.Contains(out, "3 re-wrapped, 0 already") {
		t.Fatalf("rotate: %v\n%s", err, out)
	}
	if out, err = run("rotate"); err != nil || !strings.Contains(out, "0 re-wrapped, 3 already") {
		t.Fatalf("rotate again: %v\n%s", err, out)
	}
	// 3. Nothing is left under the old key, so it can go. The new key alone verifies everything.
	if out, err = run("status"); err != nil || !strings.Contains(out, "can be emptied") {
		t.Fatalf("status after: %v\n%s", err, out)
	}
	env(newFile, "")
	if out, err = run("verify"); err != nil || !strings.Contains(out, "3 data keys, 3 stored mailbox passwords and 0 database passwords opened") {
		t.Fatalf("verify with the new key only: %v\n%s", err, out)
	}
	// 4. With the OLD key alone, the data is unreadable: this is what "lose the key" looks like, and it is loud.
	env(oldFile, "")
	out, err = run("verify")
	if err == nil || strings.Count(out, "does not have") != 3 {
		t.Fatalf("verify with the wrong key: %v\n%s", err, out)
	}
	// Status must not say the old key can be dropped while data sits under a key this process does not have.
	if out, _ = run("status"); strings.Contains(out, "can be emptied") || !strings.Contains(out, "does not have") {
		t.Fatalf("status with the wrong key:\n%s", out)
	}
	// No output ever contains key material.
	for _, k := range []crypto.Key{oldK, newK} {
		if strings.Contains(out, k.Encoded()) {
			t.Error("a key was printed")
		}
	}
	// The flag only means something for rotate.
	if _, err := run("verify", "-n"); err == nil {
		t.Error("-n accepted by verify")
	}
}
