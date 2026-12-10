package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDefaults(t *testing.T) {
	c, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || c.LogFormat != "json" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if !slices.Equal(c.Roles, []string{RoleAPI, RoleWorker, RoleScheduler, RoleExport}) {
		t.Fatalf("roles = %v", c.Roles)
	}
}

func TestTheWatchedFolderIsConfigurableAndCanBeOff(t *testing.T) {
	c, err := load(nil)
	if err != nil || c.WatchFolder != "INBOX" {
		t.Fatalf("default: %q %v", c.WatchFolder, err)
	}
	c, err = load([]string{"FRK_WATCH_FOLDER=Archive"})
	if err != nil || c.WatchFolder != "Archive" {
		t.Fatalf("a folder: %q %v", c.WatchFolder, err)
	}
	c, err = load([]string{"FRK_WATCH_FOLDER=none"})
	if err != nil || c.WatchFolder != "" {
		t.Fatalf("none turns the watch off: %q %v", c.WatchFolder, err)
	}
}

func TestOCRIsAutoOrOff(t *testing.T) {
	c, err := load(nil)
	if err != nil || c.OCR != "auto" {
		t.Fatalf("default: %q %v", c.OCR, err)
	}
	c, err = load([]string{"FRK_OCR=OFF", "FRK_TESSERACT=/opt/t"})
	if err != nil || c.OCR != "off" || c.Tesseract != "/opt/t" {
		t.Fatalf("off: %+v %v", c, err)
	}
	if _, err = load([]string{"FRK_OCR=maybe"}); err == nil {
		t.Fatal("an unknown value must be refused")
	}
	c, err = load([]string{"FRK_OCR_LANG=eng+nld+fra"})
	if err != nil || c.OCRLang != "eng+nld+fra" {
		t.Fatalf("several languages: %+v %v", c, err)
	}
	for _, bad := range []string{"-c tessedit", "eng nld", "ENG", "e", "eng+", ""} {
		if _, err = load([]string{"FRK_OCR_LANG=" + bad}); err == nil {
			t.Fatalf("%q must be refused: it ends up on a command line", bad)
		}
	}
}

func TestEnvOverridesAndRoles(t *testing.T) {
	c, err := load([]string{"FRK_HTTP_ADDR=:9000", "FRK_ROLES=api, worker", "FRK_LOG_LEVEL=debug", "UNRELATED=x"})
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":9000" || !c.HasRole(RoleAPI) || !c.HasRole(RoleWorker) || c.HasRole(RoleScheduler) {
		t.Fatalf("unexpected config: %+v", c)
	}
}

func TestSecretFromFileWinsAndIsRedacted(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dburl")
	if err := os.WriteFile(p, []byte("postgres://u:pw@h/db\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := load([]string{"FRK_DATABASE_URL=ignored", "FRK_DATABASE_URL_FILE=" + p})
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURL != "postgres://u:pw@h/db" {
		t.Fatalf("database url = %q", c.DatabaseURL)
	}
	out, err := c.Redacted()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "pw@h") {
		t.Fatalf("secret leaked in redacted output: %s", out)
	}
}

func TestMissingSecretFileFails(t *testing.T) {
	if _, err := load([]string{"FRK_DATABASE_URL_FILE=/nonexistent/secret"}); err == nil {
		t.Fatal("expected error for unreadable secret file")
	}
}

func TestValidation(t *testing.T) {
	for _, env := range [][]string{
		{"FRK_ROLES=bogus"},
		{"FRK_LOG_LEVEL=loud"},
		{"FRK_LOG_FORMAT=xml"},
	} {
		if _, err := load(env); err == nil {
			t.Errorf("expected validation error for %v", env)
		}
	}
}

func TestRateLimitAndProxyDefaultsAndParsing(t *testing.T) {
	c, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.RateLimitRPS != 20 || c.RateLimitBurst != 60 || c.AuthRateLimitRPS != 0.5 || c.AuthRateLimitBurst != 10 || len(c.TrustedProxies) != 0 {
		t.Fatalf("defaults: %+v", c)
	}
	c, err = load([]string{"FRK_RATE_LIMIT_RPS=2.5", "FRK_RATE_LIMIT_BURST=7", "FRK_TRUSTED_PROXIES=10.0.0.0/8, 192.0.2.1,fd00::/8"})
	if err != nil {
		t.Fatal(err)
	}
	prefixes, err := c.TrustedProxyPrefixes()
	if err != nil || c.RateLimitRPS != 2.5 || c.RateLimitBurst != 7 || len(prefixes) != 3 {
		t.Fatalf("parsed: %+v %v %v", c, prefixes, err)
	}
	if prefixes[1].Bits() != 32 {
		t.Errorf("a bare address must be a /32, got %v", prefixes[1])
	}
	for _, env := range [][]string{{"FRK_TRUSTED_PROXIES=not-a-cidr"}, {"FRK_RATE_LIMIT_RPS=0"}, {"FRK_RATE_LIMIT_BURST=0"}, {"FRK_AUTH_RATE_LIMIT_RPS=0"}, {"FRK_AUTH_RATE_LIMIT_BURST=0"}} {
		if _, err := load(env); err == nil {
			t.Errorf("%v was accepted", env)
		}
	}
}

func TestPreviousMasterKeysAreAList(t *testing.T) {
	c, err := load([]string{"FRK_MASTER_KEY_FILE=/run/keys/new", "FRK_MASTER_KEY_PREVIOUS_FILES= /run/keys/old1 , /run/keys/old2,"})
	if err != nil {
		t.Fatal(err)
	}
	if c.MasterKeyFile != "/run/keys/new" || !slices.Equal(c.MasterKeyPreviousFiles, []string{"/run/keys/old1", "/run/keys/old2"}) {
		t.Errorf("%q %q", c.MasterKeyFile, c.MasterKeyPreviousFiles)
	}
	if c, _ := load(nil); len(c.MasterKeyPreviousFiles) != 0 {
		t.Errorf("a default list of previous keys: %q", c.MasterKeyPreviousFiles)
	}
}
