package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"candle/secret"
	"candle/trading"
)

// useVault makes the credential store an in-memory one for the test: the
// tests never touch the machine's Keychain.
func useVault(t *testing.T) *secret.Memory {
	t.Helper()
	m := secret.NewMemory()
	vault = m
	t.Cleanup(func() { vault = nil })
	return m
}

// settings.json and its folder are the user's alone, even over a file
// that was readable by everyone.
func TestSettingsFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no POSIX modes")
	}
	dir := filepath.Join(t.TempDir(), "OpenBar")
	os.MkdirAll(dir, 0o755)
	file := filepath.Join(dir, "settings.json")
	os.WriteFile(file, []byte("{}"), 0o644)
	os.WriteFile(file+".tmp", nil, 0o644) // a crash's leftover
	if err := saveSettings(file, defaultSettings()); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
		t.Fatalf("settings.json is %v", info.Mode().Perm())
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("the settings folder is %v", info.Mode().Perm())
	}
}

// A settings file from before the vault has its 快期 password moved into the
// vault as it is read; the file keeps no password, a bundle no trace of it,
// and clearing the password clears the vault.
func TestTqPasswordMovesIntoVault(t *testing.T) {
	m := useVault(t)
	file := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(file, []byte(`{"TqUser":"me","TqPass":"tq-secret-pass"}`), 0o644)
	s := loadSettings(file)
	if s.TqUser != "me" || s.TqPass != "tq-secret-pass" {
		t.Fatalf("loaded %q %q", s.TqUser, s.TqPass)
	}
	data, _ := os.ReadFile(file)
	if strings.Contains(string(data), "tq-secret-pass") || !strings.Contains(string(data), `"TqPassIn": "memory"`) {
		t.Fatalf("settings.json after the move:\n%s", data)
	}
	if got := loadSettings(file); got.TqPass != "tq-secret-pass" {
		t.Fatalf("reloaded password %q", got.TqPass)
	}

	a := testAppFrom(loadSettings(file))
	a.file = file
	bundle, err := a.bundle(a.set.SyncAt)
	if err != nil || strings.Contains(string(bundle), "TqPass") || strings.Contains(string(bundle), "tq-secret-pass") {
		t.Fatalf("the bundle carries the password or its store: %v\n%s", err, bundle)
	}

	s.TqPass = ""
	if err := saveSettings(file, s); err != nil {
		t.Fatal(err)
	}
	if keys := m.Keys(); len(keys) != 0 {
		t.Fatalf("the cleared password stayed in the vault: %v", keys)
	}
}

// OANDA's token, which can trade the account, and the Twelve Data key go the
// same way: out of the file as it is read, into the vault, back on the next
// start, and gone from both once cleared. No bundle says where they are.
func TestFeedKeysMoveIntoVault(t *testing.T) {
	m := useVault(t)
	file := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(file, []byte(`{"Oanda":{"Token":"oanda-secret","Account":"101-001","Live":true},"TwelveData":{"Key":"twelve-secret","First":true}}`), 0o600)
	for range 2 { // from the old file, then from the one it left
		s := loadSettings(file)
		if s.Oanda != (oandaSettings{Token: "oanda-secret", Account: "101-001", Live: true}) || s.TwelveData != (twelveSettings{Key: "twelve-secret", First: true}) {
			t.Fatalf("loaded %+v, %+v", s.Oanda, s.TwelveData)
		}
		data, _ := os.ReadFile(file)
		if strings.Contains(string(data), "secret") || !strings.Contains(string(data), "101-001") {
			t.Fatalf("settings.json after the move:\n%s", data)
		}
	}

	vault = unreachable{m} // as a locked keychain: what it holds is not lost
	s := loadSettings(file)
	if err := saveSettings(file, s); err != nil {
		t.Fatal(err)
	}
	vault = m
	s = loadSettings(file)
	if s.Oanda.Token != "oanda-secret" || s.TwelveData.Key != "twelve-secret" {
		t.Fatalf("after a save without the vault: %+v, %+v", s.Oanda, s.TwelveData)
	}
	a := testAppFrom(s)
	a.file = file
	bundle, err := a.bundle(a.set.SyncAt)
	if err != nil || strings.Contains(string(bundle), "secret") || strings.Contains(string(bundle), "TokenIn") || strings.Contains(string(bundle), "KeyIn") {
		t.Fatalf("the bundle carries a key or its store: %v\n%s", err, bundle)
	}

	s.Oanda.Token, s.TwelveData.Key = "", ""
	if err := saveSettings(file, s); err != nil {
		t.Fatal(err)
	}
	if keys := m.Keys(); len(keys) != 0 {
		t.Fatalf("the cleared keys stayed in the vault: %v", keys)
	}
}

// unreachable is a vault that can be asked nothing now.
type unreachable struct{ secret.Store }

func (unreachable) Get(string) (string, error) { return "", errors.New("locked") }

// The exchange API dialog says where the keys go and to give them no
// withdrawal permission; saved, they are in the vault, not accounts.json,
// and 删除账户 twice takes the account and its keys away.
func TestExchangeDialogKeepsKeysInVault(t *testing.T) {
	a, _ := tradingTestApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	for _, want := range []string{"本地明文存储（0600 权限）：本机没有可用的系统凭据库，密钥保存在只有你能读取的账户文件中", "安全提醒：请只使用没有提币权限的交易或只读 API Key，并在交易所为它绑定 IP 白名单。"} {
		if !tt.HasText(want) {
			t.Fatalf("the dialog does not say %q", want)
		}
	}

	m := useVault(t)
	tt = newTester(a, true) // the store is chosen once, at start
	if !tt.HasText("凭据保存在系统凭据库") {
		t.Fatal("the dialog does not say the keys go to the credential store")
	}
	a.trading.Config.Secret = "dialog-secret"
	click(t, tt, "保存账户配置")
	data, _ := os.ReadFile(a.tradingPath())
	if len(a.trading.Profiles) != 1 || strings.Contains(string(data), "dialog-secret") || len(m.Keys()) != 1 {
		t.Fatalf("saved %d accounts, vault %v, accounts.json:\n%s", len(a.trading.Profiles), m.Keys(), data)
	}
	if got, err := trading.LoadConfigs(a.tradingPath(), vault); err != nil || got[0].Secret != "dialog-secret" {
		t.Fatalf("loaded %+v, %v", got, err)
	}

	click(t, tt, "删除账户")
	if len(a.trading.Profiles) != 1 {
		t.Fatal("one click deleted the account")
	}
	click(t, tt, "删除账户")
	if got, err := trading.LoadConfigs(a.tradingPath(), vault); err != nil || len(got) != 0 || len(a.trading.Profiles) != 0 || len(m.Keys()) != 0 {
		t.Fatalf("after deleting: file %v (%v), profiles %d, vault %v", got, err, len(a.trading.Profiles), m.Keys())
	}
}
