package main

import (
	"fmt"
	"net/url"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/config"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/crypto"
)

func authConfig(cfg config.Config) (auth.Config, error) {
	base, err := url.Parse(cfg.BaseURL)
	if err != nil {
		return auth.Config{}, fmt.Errorf("FRK_BASE_URL: %w", err)
	}
	ac := auth.Config{
		BaseURL: base, IssuerURL: cfg.OIDCIssuerURL, ClientID: cfg.OIDCClientID, ClientSecret: cfg.OIDCClientSecret,
		RoleClaim: cfg.RoleClaim, AdminGroups: cfg.AdminGroups, UserGroups: cfg.UserGroups,
		IdleTimeout: cfg.SessionIdleTimeout, AbsoluteTimeout: cfg.SessionAbsoluteTimeout, GroupsRecheck: cfg.GroupsRecheck,
	}
	return ac, ac.Validate()
}

// loadKeyring reads the master key from FRK_MASTER_KEY_FILE. The server refuses to start without it: stored
// mailbox passwords and refresh tokens cannot be protected otherwise.
func loadKeyring(cfg config.Config) (*crypto.Keyring, error) {
	if cfg.MasterKeyFile == "" {
		return nil, fmt.Errorf("FRK_MASTER_KEY_FILE is not set. Create one with: frk keys generate > master.key && chmod 600 master.key")
	}
	k, err := crypto.LoadKeyFile(cfg.MasterKeyFile)
	if err != nil {
		return nil, err
	}
	var previous []crypto.Key
	for _, f := range cfg.MasterKeyPreviousFiles {
		pk, err := crypto.LoadKeyFile(f)
		if err != nil {
			return nil, fmt.Errorf("FRK_MASTER_KEY_PREVIOUS_FILES: %w", err)
		}
		previous = append(previous, pk)
	}
	return crypto.NewKeyringWithPrevious(k, previous...)
}
