package trading

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"candle/secret"
)

// An accounts.json from before the vault has its keys moved into the vault
// as it is read, the file left with where they went and no key of theirs.
func TestLegacyAccountKeysMoveIntoVault(t *testing.T) {
	file := filepath.Join(t.TempDir(), "trading", "accounts.json")
	os.MkdirAll(filepath.Dir(file), 0o755)
	legacy := `[{"ID":"account-1","Name":"Main","Exchange":"okx","Market":"spot","APIKey":"legacy-key","Secret":"legacy-secret","Passphrase":"legacy-pass","Demo":true}]`
	if err := os.WriteFile(file, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	vault := secret.NewMemory()
	got, err := LoadConfigs(file, vault)
	if err != nil || len(got) != 1 || got[0].APIKey != "legacy-key" || got[0].Secret != "legacy-secret" || got[0].Passphrase != "legacy-pass" {
		t.Fatalf("loaded %+v, %v", got, err)
	}
	data, _ := os.ReadFile(file)
	for _, s := range []string{"legacy-key", "legacy-secret", "legacy-pass"} {
		if strings.Contains(string(data), s) {
			t.Fatalf("accounts.json still holds %q:\n%s", s, data)
		}
	}
	if !strings.Contains(string(data), `"Vault": "memory"`) {
		t.Fatalf("accounts.json does not say where the keys went:\n%s", data)
	}
	if info, _ := os.Stat(file); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("accounts.json is %v", info.Mode().Perm())
	}
	again, err := LoadConfigs(file, vault)
	if err != nil || again[0].Secret != "legacy-secret" {
		t.Fatalf("reloaded %+v, %v", again, err)
	}
	// A file whose keys are in a vault this machine cannot open is an error,
	// not accounts without keys a save would then drop.
	if _, err := LoadConfigs(file, nil); err == nil {
		t.Fatal("loaded vaulted accounts with no vault")
	}
}

// An account deleted, its keys leave the vault with it.
func TestDeletedAccountKeysLeaveVault(t *testing.T) {
	file := filepath.Join(t.TempDir(), "trading", "accounts.json")
	vault := secret.NewMemory()
	a := Config{ID: "account-a", Exchange: Binance, Market: Spot, APIKey: "a-key", Secret: "a-secret"}
	b := Config{ID: "account-b", Exchange: Binance, Market: Spot, APIKey: "b-key", Secret: "b-secret"}
	if err := SaveConfigs(file, []Config{a, b}, vault); err != nil {
		t.Fatal(err)
	}
	if keys := vault.Keys(); len(keys) != 2 {
		t.Fatalf("vault holds %v", keys)
	}
	if err := SaveConfigs(file, []Config{b}, vault); err != nil {
		t.Fatal(err)
	}
	if keys := vault.Keys(); !slices.Equal(keys, []string{"trading:account-b"}) {
		t.Fatalf("vault holds %v after deleting account-a", keys)
	}
	got, err := LoadConfigs(file, vault)
	if err != nil || len(got) != 1 || got[0].APIKey != "b-key" {
		t.Fatalf("loaded %+v, %v", got, err)
	}
}
