package trading

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNamedProfilesOfSameExchangeRoundTripWithDefault(t *testing.T) {
	file := filepath.Join(t.TempDir(), "accounts", "keys.json")
	first := Config{ID: "personal", Name: "Personal", Exchange: Binance, Market: Perpetual, APIKey: "key1", Secret: "secret1"}
	second := first
	second.ID, second.Name, second.APIKey, second.Default = "company", "Company", "key2", true
	if err := SaveConfigs(file, []Config{first, second}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfigs(file, nil)
	if err != nil || len(got) != 2 || got[0] != first || got[1] != second {
		t.Fatalf("lost named accounts: %+v %v", got, err)
	}
	chosen, ok := DefaultConfig(got)
	if !ok || chosen.ID != "company" || chosen.APIKey != "key2" {
		t.Fatalf("wrong default: %+v %v", chosen, ok)
	}
	second.Default = false
	if _, ok := DefaultConfig([]Config{first, second}); ok {
		t.Fatal("guessed between two accounts with no default")
	}
	if chosen, ok := DefaultConfig([]Config{first}); !ok || chosen.ID != "personal" {
		t.Fatal("single account fallback missing")
	}
	first.Default, second.Default = true, true
	if err := SaveConfigs(file, []Config{first, second}, nil); err == nil {
		t.Fatal("accepted multiple defaults")
	}
	stored, err := LoadConfigs(file, nil)
	if err != nil || len(stored) != 2 || !stored[1].Default || stored[0].Default {
		t.Fatal("invalid save changed existing default")
	}
}

func TestLegacyProfilesKeepStableIdentityAndCanBecomeDefault(t *testing.T) {
	file := filepath.Join(t.TempDir(), "keys.json")
	old := `[{"Exchange":"bitget","Market":"perpetual","APIKey":"legacy-key","Secret":"legacy-secret","Passphrase":"legacy-pass"}]`
	if err := os.WriteFile(file, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	profiles, err := LoadConfigs(file, nil)
	if err != nil || len(profiles) != 1 {
		t.Fatal(profiles, err)
	}
	id := ProfileID(profiles[0])
	if id == "" || profiles[0].APIKey != "legacy-key" {
		t.Fatal("legacy identity or credentials lost")
	}
	profiles[0].Default = true
	if err := SaveConfigs(file, profiles, nil); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfigs(file, nil)
	if err != nil || ProfileID(loaded[0]) != id || !loaded[0].Default {
		t.Fatal("legacy migration changed identity", err)
	}
	duplicate := profiles[0]
	duplicate.AccountMode = "classic"
	duplicate.Default = false
	if err := SaveConfigs(file, []Config{profiles[0], duplicate}, nil); err == nil {
		t.Fatal("accepted duplicate legacy classic account")
	}
}

func TestLegacyProfilesWithDifferentKeysAreDistinct(t *testing.T) {
	first := Config{Exchange: Binance, Market: Perpetual, APIKey: "key-one", Secret: "secret-one"}
	second := Config{Exchange: Binance, Market: Perpetual, APIKey: "key-two", Secret: "secret-two"}
	a, b := ProfileID(first), ProfileID(second)
	if a == b {
		t.Fatalf("two legacy accounts share one id %q", a)
	}
	if a != ProfileID(first) || b != ProfileID(second) {
		t.Fatal("legacy ids are not stable across lookups")
	}
	file := filepath.Join(t.TempDir(), "keys.json")
	if err := SaveConfigs(file, []Config{first, second}, nil); err != nil {
		t.Fatalf("two different legacy accounts were rejected: %v", err)
	}
	loaded, err := LoadConfigs(file, nil)
	if err != nil || len(loaded) != 2 || loaded[0].ID != a || loaded[1].ID != b {
		t.Fatalf("legacy ids changed after reload: %+v %v", loaded, err)
	}
}
