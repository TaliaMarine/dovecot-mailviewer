// Package config loads Franking's configuration from FRK_* environment
// variables. Secrets may be supplied as mounted files (FRK_<NAME>_FILE), which
// is how they arrive in Kubernetes (01 §4, P0).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/env/v2"
	"github.com/knadh/koanf/v2"
)

// Roles a process instance can run (01 §1).
const (
	RoleAPI       = "api"
	RoleWorker    = "worker"
	RoleScheduler = "scheduler"
	// RoleExport writes the exports. It runs in the same process as the api, which serves the files it writes.
	RoleExport = "export"
)

// Config is the validated runtime configuration.
type Config struct {
	HTTPAddr      string   `koanf:"http_addr"`
	LogLevel      string   `koanf:"log_level"`
	LogFormat     string   `koanf:"log_format"` // json | text
	Roles         []string `koanf:"roles"`      // api, worker, scheduler, export ("all" expands to every role)
	DatabaseURL   string   `koanf:"database_url"`
	MasterKeyFile string   `koanf:"master_key_file"`
	// MasterKeyPreviousFiles lists earlier master keys (comma-separated paths), only while a rotation is under way:
	// values sealed under them still open, and nothing new is sealed with them (`frk keys rotate`).
	MasterKeyPreviousFiles []string `koanf:"master_key_previous_files"`
	// BaseURL is where users reach the app. It decides the OIDC redirect URI, the allowed Origin, and cookie flags.
	BaseURL string `koanf:"base_url"`

	// Sign-in with an OIDC provider (02 §1). The client secret may come from FRK_OIDC_CLIENT_SECRET_FILE.
	OIDCIssuerURL    string   `koanf:"oidc_issuer_url"`
	OIDCClientID     string   `koanf:"oidc_client_id"`
	OIDCClientSecret string   `koanf:"oidc_client_secret"`
	RoleClaim        string   `koanf:"role_claim"`
	AdminGroups      []string `koanf:"admin_groups"`
	UserGroups       []string `koanf:"user_groups"`

	SessionIdleTimeout     time.Duration `koanf:"session_idle_timeout"`
	SessionAbsoluteTimeout time.Duration `koanf:"session_absolute_timeout"`
	GroupsRecheck          time.Duration `koanf:"groups_recheck"`

	// IMAPAddr is the Dovecot IMAPS listener (host:port) the app reads mail from. IMAPCAFile is a PEM file to trust
	// instead of the system roots, for a self-signed server.
	IMAPAddr   string `koanf:"imap_addr"`
	IMAPCAFile string `koanf:"imap_ca_file"`

	// WatchFolder is the folder whose changes are watched live, so that new mail reaches the index within seconds
	// (docs/spec/04 §3). Every other folder is covered by the periodic poll. "none" turns the watch off, so that every
	// folder, INBOX included, is read by the poll alone. Stored as "" for "none".
	WatchFolder string `koanf:"watch_folder"`

	// PdfToText is the path of poppler's pdftotext, which reads the text of PDF attachments so that it can be searched. Empty
	// looks for it on the PATH; with none, PDFs are indexed by name only.
	PdfToText string `koanf:"pdftotext"`

	// OCR reads the text of pictures and of PDFs that are scans, in a job of its own (docs/spec/04 §3, G-18). "auto" (the
	// default) turns it on when tesseract is found, "off" turns it off. Tesseract and pdftoppm are looked for on the PATH
	// unless FRK_TESSERACT and FRK_PDFTOPPM give their paths.
	OCR string `koanf:"ocr"`
	// OCRLang is tesseract's language, or several joined with +, such as eng+nld+fra. Each needs its data file installed.
	OCRLang string `koanf:"ocr_lang"`
	// ExportDir is where exports are written, for the instance that runs the export role. It must be writable, and be there
	// for as long as an export is to be downloadable. Empty uses a folder in the system's temporary directory.
	ExportDir string `koanf:"export_dir"`
	// ExportTTL is how long an export is kept. ExportMax is the most messages one export may hold (there is no whole-mailbox
	// export, docs/spec/09 §3).
	ExportTTL time.Duration `koanf:"export_ttl"`
	ExportMax int           `koanf:"export_max_messages"`
	// MCP is the endpoint for AI agents (docs/spec/10). It is off unless turned on. MCPAddr, when set, serves it on a listener of its
	// own (":8090"), so that it can be reached from the internal network only (G-34) while the web address is public; empty
	// serves /mcp on the web address. MCPTokenMaxDays is the longest an access token may live, and MCPTokenNoExpiry lets one be
	// made with no end.
	MCPEnabled bool   `koanf:"mcp_enabled"`
	MCPAddr    string `koanf:"mcp_addr"`
	// MCPURL is the address clients are told to use (it appears in the snippets of the token form). Empty means the web address
	// plus /mcp.
	MCPURL           string `koanf:"mcp_url"`
	MCPTokenMaxDays  int    `koanf:"mcp_token_max_days"`
	MCPTokenNoExpiry bool   `koanf:"mcp_token_no_expiry"`
	// OCRParallel is how many messages the OCR job reads at once, each with one tesseract on one thread. Size it to the cores
	// the worker may use.
	OCRParallel int    `koanf:"ocr_parallel"`
	Tesseract   string `koanf:"tesseract"`
	PdfToPPM    string `koanf:"pdftoppm"`

	// Each user's data lives in a database of their own (ISO-1). UserDBPrefix starts the names of those databases and
	// roles; it keeps installations that share a Postgres server apart. UserDBRevokeShared also closes the server's
	// shared databases (postgres, template1) to those roles: turn it on only for a server that is Franking's alone.
	UserDBPrefix       string `koanf:"userdb_prefix"`
	UserDBRevokeShared bool   `koanf:"userdb_revoke_shared"`
	UserDBMaxConns     int    `koanf:"userdb_max_conns"`
	// UserDBTemplate is the database each person's database is copied from. template0 is right for a superuser account;
	// an account that is not one needs a template that already has the extensions (template1 on CloudNativePG).
	UserDBTemplate string `koanf:"userdb_template"`
	// UserDBBackupRole, when set, is granted CONNECT (nothing more: a backup system reads with its own privileges,
	// such as CloudNativePG's pg_read_all_data) on the control database and on every user database, so a dump taken
	// as that role covers everyone, not just the control database. Empty by default: nobody but a user's own role may
	// connect to their database (docs/ops/databases.md).
	UserDBBackupRole string `koanf:"userdb_backup_role"`

	// AutoMigrate applies pending migrations when `serve` starts (03 §6). Turn it off to run
	// `frk migrate` as a separate step, for example as a Kubernetes job.
	AutoMigrate bool `koanf:"auto_migrate"`

	// Rate limiting per client address. Probes and /metrics are exempt.
	RateLimitRPS   float64 `koanf:"rate_limit_rps"`
	RateLimitBurst int     `koanf:"rate_limit_burst"`
	// The sign-in endpoints get their own, stricter limit. Raise it for tests that sign in many times a minute.
	AuthRateLimitRPS   float64 `koanf:"auth_rate_limit_rps"`
	AuthRateLimitBurst int     `koanf:"auth_rate_limit_burst"`
	// TrustedProxies are the CIDRs whose X-Forwarded-For header is believed (ingress, load balancer).
	TrustedProxies []string `koanf:"trusted_proxies"`
}

// secretFields are the keys that may be provided through a *_FILE variable and
// must never be printed.
var secretFields = map[string]bool{"database_url": true, "oidc_client_secret": true}

var defaults = map[string]any{
	"http_addr":  ":8080",
	"log_level":  "info",
	"log_format": "json",
	"roles":      "all",

	"userdb_prefix":    "frk_u",
	"userdb_max_conns": 6,

	"auto_migrate": true,
	"base_url":     "http://localhost:8080",
	"role_claim":   "groups",
	"admin_groups": "mail-admins",
	"user_groups":  "mail-users",

	"session_idle_timeout":     "8h",
	"session_absolute_timeout": "168h",
	"groups_recheck":           "15m",

	"watch_folder":        "INBOX",
	"ocr":                 "auto",
	"ocr_lang":            "eng",
	"ocr_parallel":        2,
	"export_ttl":          "72h",
	"export_max_messages": 50000,
	"mcp_enabled":         false,
	"mcp_token_max_days":  365,
	"userdb_template":     "template0",

	"auth_rate_limit_rps":   0.5,
	"auth_rate_limit_burst": 10,
	"rate_limit_rps":        20,
	"rate_limit_burst":      60,
}

// Load reads configuration from the process environment.
func Load() (Config, error) {
	return load(os.Environ())
}

func load(environ []string) (Config, error) {
	k := koanf.New(".")
	if err := k.Load(confmap.Provider(defaults, "."), nil); err != nil {
		return Config{}, err
	}
	err := k.Load(env.Provider(".", env.Opt{
		Prefix: "FRK_",
		TransformFunc: func(key, value string) (string, any) {
			return strings.ToLower(strings.TrimPrefix(key, "FRK_")), value
		},
		EnvironFunc: func() []string { return environ },
	}), nil)
	if err != nil {
		return Config{}, err
	}

	// FRK_<SECRET>_FILE wins over an inline value, so a mounted Secret is authoritative.
	for name := range secretFields {
		path := k.String(name + "_file")
		if path == "" {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("config: reading %s_file: %w", name, err)
		}
		if err := k.Set(name, strings.TrimSpace(string(b))); err != nil {
			return Config{}, err
		}
	}

	var c Config
	if err := k.Unmarshal("", &c); err != nil {
		return Config{}, err
	}
	// koanf yields a single string for roles; split it.
	if raw := k.String("roles"); raw != "" {
		c.Roles = splitList(raw)
	}
	c.MasterKeyPreviousFiles = splitPlain(k.String("master_key_previous_files"))
	c.TrustedProxies = splitPlain(k.String("trusted_proxies"))
	c.AdminGroups = splitPlain(k.String("admin_groups"))
	c.UserGroups = splitPlain(k.String("user_groups"))
	if strings.EqualFold(strings.TrimSpace(c.WatchFolder), "none") {
		c.WatchFolder = "" // the watch is off: every folder is read by the poll
	}
	if !ocrLangPattern.MatchString(c.OCRLang) {
		return Config{}, fmt.Errorf("FRK_OCR_LANG must be tesseract language codes joined with +, such as eng+nld+fra, not %q", c.OCRLang)
	}
	switch c.OCR = strings.ToLower(strings.TrimSpace(c.OCR)); c.OCR {
	case "auto", "off":
	default:
		return Config{}, fmt.Errorf("FRK_OCR must be auto or off, not %q", c.OCR)
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func splitPlain(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func splitList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if slices.Contains(out, "all") {
		return []string{RoleAPI, RoleWorker, RoleScheduler, RoleExport}
	}
	return out
}

// HasRole reports whether this instance runs the given role.
func (c Config) HasRole(r string) bool { return slices.Contains(c.Roles, r) }

// Validate checks the configuration at boot.
func (c Config) Validate() error {
	var errs []error
	if c.HTTPAddr == "" {
		errs = append(errs, errors.New("FRK_HTTP_ADDR must not be empty"))
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(c.LogLevel)); err != nil {
		errs = append(errs, fmt.Errorf("FRK_LOG_LEVEL %q is not a valid level", c.LogLevel))
	}
	if c.LogFormat != "json" && c.LogFormat != "text" {
		errs = append(errs, fmt.Errorf("FRK_LOG_FORMAT %q must be json or text", c.LogFormat))
	}
	if len(c.Roles) == 0 {
		errs = append(errs, errors.New("FRK_ROLES must name at least one of api, worker, scheduler, export, all"))
	}
	for _, r := range c.Roles {
		if r != RoleAPI && r != RoleWorker && r != RoleScheduler && r != RoleExport {
			errs = append(errs, fmt.Errorf("FRK_ROLES: unknown role %q", r))
		}
	}
	if c.RateLimitRPS <= 0 || c.RateLimitBurst < 1 || c.AuthRateLimitRPS <= 0 || c.AuthRateLimitBurst < 1 {
		errs = append(errs, errors.New("the rate limits (FRK_RATE_LIMIT_*, FRK_AUTH_RATE_LIMIT_*) need an RPS above 0 and a burst of at least 1"))
	}
	if _, err := c.TrustedProxyPrefixes(); err != nil {
		errs = append(errs, err)
	}
	if c.UserDBMaxConns < 1 || c.UserDBMaxConns > 100 {
		errs = append(errs, errors.New("FRK_USERDB_MAX_CONNS must be between 1 and 100"))
	}
	return errors.Join(errs...)
}

// TrustedProxyPrefixes parses FRK_TRUSTED_PROXIES. Bare addresses count as /32 or /128.
func (c Config) TrustedProxyPrefixes() ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range c.TrustedProxies {
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p)
		} else if a, err := netip.ParseAddr(s); err == nil {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		} else {
			return nil, fmt.Errorf("FRK_TRUSTED_PROXIES: %q is not an address or CIDR", s)
		}
	}
	return out, nil
}

// SlogLevel returns the parsed log level. Validate guarantees it parses.
func (c Config) SlogLevel() slog.Level {
	var l slog.Level
	_ = l.UnmarshalText([]byte(c.LogLevel))
	return l
}

// Redacted returns the configuration as JSON with secrets masked, for
// `frk config print`.
func (c Config) Redacted() ([]byte, error) {
	if c.DatabaseURL != "" {
		c.DatabaseURL = "***"
	}
	if c.OIDCClientSecret != "" {
		c.OIDCClientSecret = "***"
	}
	return json.MarshalIndent(c, "", "  ")
}

// ocrLangPattern is what tesseract's -l takes: language codes (eng, nld, chi_sim) joined with +. It is checked because it
// ends up on a command line, where a leading dash would be an option.
var ocrLangPattern = regexp.MustCompile(`^[a-z][a-z_]{2,15}(\+[a-z][a-z_]{2,15})*$`)
