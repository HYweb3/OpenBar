package trading

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"candle/secret"
)

// storedConfig is an account as accounts.json keeps it. With Vault set its
// keys are in that credential store, under vaultKey, and blank here; without
// it the keys are here, in a file only its owner can read.
type storedConfig struct {
	ID, Name                   string
	Default                    bool
	Exchange                   Exchange
	Market                     Market
	AccountMode                string
	Site                       string `json:",omitempty"`
	APIKey, Secret, Passphrase string `json:",omitempty"`
	Vault                      string `json:",omitempty"`
	Demo                       bool
	Gateway, AccountID         string `json:",omitempty"`
}

// credentials are an account's keys as one credential store entry holds them.
type credentials struct {
	APIKey, Secret, Passphrase string `json:",omitempty"`
}

func vaultKey(c Config) string { return "trading:" + ProfileID(c) }

func readRecords(path string) ([]storedConfig, error) {
	info, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, errors.New("Cannot read exchange credentials")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("Exchange credentials must be a regular file")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, errors.New("Cannot read exchange credentials")
	}
	if len(b) > 1024*1024 {
		return nil, errors.New("Exchange credentials file is too large")
	}
	var records []storedConfig
	if json.Unmarshal(b, &records) != nil {
		return nil, errors.New("Invalid exchange credentials file")
	}
	return records, nil
}

// LoadConfigs reads the accounts, their keys from vault where the file says
// they are there. Keys a file from an older version holds in the clear move
// into vault, and out of the file, as they are read.
func LoadConfigs(path string, vault secret.Store) ([]Config, error) {
	records, e := readRecords(path)
	if e != nil {
		return nil, e
	}
	var out []Config
	inline := false
	for _, r := range records {
		cfg := Config{ID: r.ID, Name: r.Name, Default: r.Default, Exchange: r.Exchange, Market: r.Market, AccountMode: r.AccountMode, Site: r.Site, APIKey: r.APIKey, Secret: r.Secret, Passphrase: r.Passphrase, Demo: r.Demo, Gateway: r.Gateway, AccountID: r.AccountID}
		if r.Vault != "" {
			if vault == nil {
				return nil, errors.New("Exchange credentials are in a system credential store this machine cannot open")
			}
			raw, e := vault.Get(vaultKey(cfg))
			var c credentials
			if e != nil || json.Unmarshal([]byte(raw), &c) != nil {
				return nil, errors.New("Cannot read exchange credentials from the system credential store")
			}
			cfg.APIKey, cfg.Secret, cfg.Passphrase = c.APIKey, c.Secret, c.Passphrase
		} else if r.APIKey != "" || r.Secret != "" || r.Passphrase != "" {
			inline = true
		}
		if e := cfg.Validate(); e != nil {
			return nil, e
		}
		out = append(out, cfg)
	}
	if e := validateProfiles(out); e != nil {
		return nil, e
	}
	if inline && vault != nil {
		SaveConfigs(path, out, vault) // the migration; the file read stays usable if it fails
	}
	return out, nil
}

func validateProfiles(configs []Config) error {
	seen := map[string]bool{}
	defaults := 0
	for _, c := range configs {
		id := ProfileID(c)
		if seen[id] {
			return errors.New("Duplicate exchange account")
		}
		seen[id] = true
		if c.Default {
			defaults++
		}
		if len(c.ID) > 128 || len(c.Name) > 120 {
			return errors.New("Exchange account name or ID is too long")
		}
	}
	if defaults > 1 {
		return errors.New("Only one default exchange account is allowed")
	}
	return nil
}

// SaveConfigs atomically replaces a private credential file. Use a dedicated
// directory outside settings sync. With a vault the keys go there and the
// file keeps only where; an account no longer saved, or no longer kept in
// the vault, has its keys deleted from it. A key the vault refuses stays in
// the file, which only its owner can read.
func SaveConfigs(path string, configs []Config, vault secret.Store) error {
	if e := validateProfiles(configs); e != nil {
		return e
	}
	previous, _ := readRecords(path)
	var records []storedConfig
	vaulted := map[string]bool{}
	for _, c := range configs {
		if e := c.Validate(); e != nil {
			return e
		}
		// Migrate a legacy credential file once: persist the stable id so
		// future edits keep the same run bindings and account caches. Do it
		// before the vault key is derived so both agree on the account id.
		if c.ID == "" {
			c.ID = ProfileID(c)
		}
		r := storedConfig{ID: c.ID, Name: c.Name, Default: c.Default, Exchange: c.Exchange, Market: c.Market, AccountMode: c.AccountMode, Site: c.Site, APIKey: c.APIKey, Secret: c.Secret, Passphrase: c.Passphrase, Demo: c.Demo, Gateway: c.Gateway, AccountID: c.AccountID}
		if vault != nil && (c.APIKey != "" || c.Secret != "" || c.Passphrase != "") {
			raw, _ := json.Marshal(credentials{c.APIKey, c.Secret, c.Passphrase})
			if vault.Set(vaultKey(c), string(raw)) == nil {
				r.APIKey, r.Secret, r.Passphrase, r.Vault = "", "", "", vault.BackendName()
				vaulted[vaultKey(c)] = true
			}
		}
		records = append(records, r)
	}
	b, e := json.MarshalIndent(records, "", "  ")
	if e != nil {
		return e
	}
	if e := writePrivate(path, b); e != nil {
		return e
	}
	for _, r := range previous {
		key := vaultKey(Config{ID: r.ID, Exchange: r.Exchange, Market: r.Market, AccountMode: r.AccountMode, Site: r.Site, Demo: r.Demo})
		if r.Vault != "" && vault != nil && !vaulted[key] {
			vault.Delete(key)
		}
	}
	return nil
}

// writePrivate replaces path with data, readable by its owner only, in a
// directory only its owner can open.
func writePrivate(path string, b []byte) error {
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0o700); e != nil {
		return errors.New("Cannot create exchange credentials directory")
	}
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("Exchange credentials directory must be a real directory")
	}
	if e = os.Chmod(dir, 0o700); e != nil {
		return e
	}
	if info, e = os.Lstat(path); e == nil && !info.Mode().IsRegular() {
		return errors.New("Exchange credentials must be a regular file")
	}
	f, e := os.CreateTemp(dir, ".accounts-*")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if e = f.Chmod(0o600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		return errors.New("Cannot save exchange credentials")
	}
	if e = os.Rename(tmp, path); e != nil {
		return errors.New("Cannot replace exchange credentials")
	}
	return nil
}
