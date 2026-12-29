package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/secret"
	"candle/trading"
)

const testSyncPassword = "correct horse"

func apiAccount(id, name, key string) trading.Config {
	return trading.Config{ID: id, Name: name, Exchange: trading.Binance, Market: trading.Spot, APIKey: key, Secret: "SECRET-" + key}
}

func accountNames(a *application) (out []string) {
	for _, c := range a.trading.Profiles {
		out = append(out, c.Name+":"+c.APIKey+":"+c.Secret)
	}
	slices.Sort(out)
	return out
}

// lockedPair is two machines syncing through one folder, the first with
// accounts and a sync password, the second not told it yet.
func lockedPair(t *testing.T) (a, b *application, file string) {
	noSyncDelay(t)
	dir := t.TempDir()
	a = syncMachine(t, "")
	if err := a.saveAccounts([]trading.Config{apiAccount("account-1", "main", "PLAIN-KEY-1"), apiAccount("account-2", "alt", "PLAIN-KEY-2")}); err != nil {
		t.Fatal(err)
	}
	a.trading.Profiles[1].Default = true
	a.set.Oanda = oandaSettings{Token: "PLAIN-OANDA", Account: "001-001-1234567-001"}
	a.set.Mail = mailSettings{Host: "smtp.example.com", User: "PLAIN-USER", Pass: "PLAIN-MAIL"}
	a.set.TradeNotify.Webhook = "https://PLAIN-NOTIFY"
	a.set.OrderConfirm.SkipCancel = true
	a.set.RealStopPresets = map[string]realStopPreset{"binance|spot|BTCUSDT": {SL: "1", TP: "2"}}
	a.set.Alerts = []priceAlert{{ID: nextID(0), Symbol: "BTCUSDT", Price: 1, Cond: "up", Active: true, NoToast: true, NoDesktop: true, Webhook: "https://PLAIN-HOOK"}}
	share(a, dir)
	a.setSyncPassword(testSyncPassword, false)
	b = syncMachine(t, dir)
	return a, b, filepath.Join(dir, syncFile)
}

// With the sync password the accounts, keys, webhooks and order settings are
// the same on every machine; the folder never shows one, and a machine
// without the password, or with a wrong one, gets none.
func TestSyncAccounts(t *testing.T) {
	a, b, file := lockedPair(t)
	data, _ := os.ReadFile(file)
	if strings.Contains(string(data), "PLAIN") || !strings.Contains(string(data), "secret/account/account-1") {
		t.Fatalf("the folder's file:\n%s", data)
	}
	if b.syncLockNow() != syncLocked || len(b.trading.Profiles) != 0 || b.set.Alerts[0].Webhook != "" || b.set.Alerts[0].NoToast {
		t.Fatalf("without the password: %v, %v, %+v", b.syncLockNow(), accountNames(b), b.set.Alerts)
	}
	b.setSyncPassword("wrong password", true)
	if b.syncer.keyErr == "" || b.syncLockNow() != syncLocked || len(b.trading.Profiles) != 0 {
		t.Fatalf("a wrong password: %q, %v", b.syncer.keyErr, accountNames(b))
	}
	b.setSyncPassword(testSyncPassword, true)
	if got := accountNames(b); !slices.Equal(got, accountNames(a)) || len(got) != 2 {
		t.Fatalf("accounts %v", got)
	}
	if def, ok := b.defaultTradingProfile(); !ok || def.ID != "account-2" {
		t.Errorf("the default account is %+v", def)
	}
	if b.set.Oanda != a.set.Oanda || b.oanda.Token != "PLAIN-OANDA" || b.set.Mail != a.set.Mail || b.set.TradeNotify != a.set.TradeNotify ||
		b.set.OrderConfirm != a.set.OrderConfirm || b.set.RealStopPresets["binance|spot|BTCUSDT"].TP != "2" {
		t.Errorf("settings %+v %+v %+v", b.set.Oanda, b.set.Mail, b.set.OrderConfirm)
	}
	if al := b.set.Alerts[0]; al.Webhook != "https://PLAIN-HOOK" || !al.NoToast {
		t.Errorf("the alert %+v", al)
	}

	held, _ := os.ReadFile(file)
	for range 2 {
		a.save()
		b.save()
	}
	if now, _ := os.ReadFile(file); string(now) != string(held) {
		t.Error("two machines alike keep writing the folder")
	}

	// each changes its own, and one is deleted
	a.saveAccounts(slices.Delete(slices.Clone(a.trading.Profiles), 0, 1))
	a.save()
	b.set.Oanda.Token = "PLAIN-NEW"
	b.saveAccounts(append(slices.Clone(b.trading.Profiles), apiAccount("account-3", "third", "PLAIN-KEY-3")))
	b.save()
	a.pullSync()
	b.pullSync()
	for name, m := range map[string]*application{"a": a, "b": b} {
		if got := accountNames(m); len(got) != 2 || !strings.HasPrefix(got[0], "alt:") || !strings.HasPrefix(got[1], "third:") || m.set.Oanda.Token != "PLAIN-NEW" {
			t.Errorf("%s has %v, OANDA %q", name, got, m.set.Oanda.Token)
		}
	}
}

// A credential store that does not answer, or accounts that cannot be read,
// deletes nothing elsewhere.
func TestSyncUnreadableAccountsStay(t *testing.T) {
	a, b, _ := lockedPair(t)
	b.setSyncPassword(testSyncPassword, true)
	a.set.Oanda.Token, a.set.Oanda.TokenIn = "", "keychain" // as loadSettings leaves it
	a.trading.Profiles = nil
	write(t, a.tradingPath(), "{damaged")
	a.save()
	b.pullSync()
	if len(b.trading.Profiles) != 2 || b.set.Oanda.Token != "PLAIN-OANDA" {
		t.Fatalf("b lost accounts: %v, %q", accountNames(b), b.set.Oanda.Token)
	}
}

// The same key typed on both machines makes one account; two accounts with
// the one ID an old version gave both stay two. A proxy running on a machine
// stays its own.
func TestSyncAccountsMeet(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	a, b := syncMachine(t, ""), syncMachine(t, "")
	a.saveAccounts([]trading.Config{apiAccount("account-a", "mac", "SAME"), apiAccount("legacy-binance-spot--false", "old a", "A")})
	b.saveAccounts([]trading.Config{apiAccount("account-b", "msi", "SAME"), apiAccount("legacy-binance-spot--false", "old b", "B")})
	b.autoTrade = autoTradeRuntime{Key: "k", Strategy: "x", AccountID: "account-b"}
	a.set.Proxy = proxySettings{Mode: "http", Host: "10.0.0.2", Port: "8080"}
	b.set.Proxy = proxySettings{Mode: "http", Host: "127.0.0.1", Port: "10808"}
	share(a, dir)
	a.setSyncPassword(testSyncPassword, false)
	share(b, dir)
	b.setSyncPassword(testSyncPassword, true)
	a.pullSync()
	for name, m := range map[string]*application{"a": a, "b": b} {
		if got := accountNames(m); !slices.Equal(got, []string{"mac:SAME:SECRET-SAME", "old a:A:SECRET-A", "old b:B:SECRET-B"}) {
			t.Errorf("%s has %v", name, got)
		}
	}
	if b.autoTrade.AccountID != "account-a" || b.autoTrade.On {
		t.Errorf("the strategy's account became %q", b.autoTrade.AccountID)
	}
	if a.set.Proxy.Host != "10.0.0.2" || b.set.Proxy.Host != "127.0.0.1" {
		t.Errorf("proxies %v, %v", a.set.Proxy, b.set.Proxy)
	}
}

// A new password locks the other machine until it is typed there; what each
// has stays, and meets again.
func TestSyncPasswordChange(t *testing.T) {
	a, b, _ := lockedPair(t)
	b.setSyncPassword(testSyncPassword, true)
	a.setSyncPassword("another password", false)
	b.pullSync()
	if b.syncLockNow() != syncLocked || len(b.trading.Profiles) != 2 {
		t.Fatalf("after the change: %v, %v", b.syncLockNow(), accountNames(b))
	}
	b.saveAccounts(append(slices.Clone(b.trading.Profiles), apiAccount("account-3", "third", "K3")))
	b.save()
	a.pullSync()
	if len(a.trading.Profiles) != 2 {
		t.Fatal("a locked machine's account came")
	}
	b.setSyncPassword("another password", true)
	a.pullSync()
	if !slices.Equal(accountNames(a), accountNames(b)) || len(a.trading.Profiles) != 3 {
		t.Fatalf("a %v, b %v", accountNames(a), accountNames(b))
	}
}

// An account in the folder that was not sealed with the password is not
// taken, nor is a deletion, nor one moved to another's place.
func TestSyncForgedAccount(t *testing.T) {
	a, b, file := lockedPair(t)
	b.setSyncPassword(testSyncPassword, true)
	var doc syncDoc
	data, _ := os.ReadFile(file)
	json.Unmarshal(data, &doc)
	one, two := doc.Items["secret/account/account-1"], doc.Items["secret/account/account-2"]
	doc.Items["secret/account/account-1"] = syncItem{two.V, one.T + 1}
	doc.Items["secret/account/account-2"] = syncItem{nil, two.T + 1}
	data, _ = json.Marshal(doc)
	write(t, file, string(data))
	want := accountNames(a)
	b.pullSync()
	a.pullSync()
	if !slices.Equal(accountNames(b), want) || !slices.Equal(accountNames(a), want) {
		t.Fatalf("a %v, b %v, want %v", accountNames(a), accountNames(b), want)
	}
}

// The toolbar open keeps the size and stops it shows from changing under an
// order; closed, it shows what came.
func TestSyncLeavesOpenOrderForm(t *testing.T) {
	a, b, _ := lockedPair(t)
	b.setSyncPassword(testSyncPassword, true)
	id := realIdentity{Config: apiAccount("account-1", "main", "PLAIN-KEY-1"), Symbol: "BTCUSDT"}
	scope := realStopScope(id)
	b.realTrade.On, b.realTrade.identity, b.realTrade.SizeMode, b.realTrade.Amount = true, id, "fixed", "0.1"
	a.set.RealSizePresets = map[string]realSizePreset{scope: {SizeMode: "fixed", Amount: "9"}}
	a.save()
	b.pullSync()
	if b.realTrade.Amount != "0.1" {
		t.Fatalf("the size being ordered became %s", b.realTrade.Amount)
	}
	b.realTrade.On = false
	b.pullSync()
	if b.realTrade.Amount != "9" || a.set.RealSizePresets[scope].Amount != "9" {
		t.Fatalf("closed, the sizes stay apart: %s, %s", b.realTrade.Amount, a.set.RealSizePresets[scope].Amount)
	}
}

// The key made of the password is in the credential store, not a file.
func TestSyncKeyInVault(t *testing.T) {
	m := useVault(t)
	a := syncMachine(t, t.TempDir())
	a.setSyncPassword(testSyncPassword, false)
	if _, err := m.Get(syncVaultName); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.syncVaultPath()); err == nil {
		t.Fatal("the key is in a file as well")
	}
	a.stopSync()
	if _, err := m.Get(syncVaultName); err != secret.ErrNotFound {
		t.Fatalf("stopping left the key: %v", err)
	}
}

func typeInto(t *testing.T, tt *ui.Tester, label, text string) {
	t.Helper()
	click(t, tt, label)
	tt.Type(text)
	tt.Frame()
}

// The settings' 同步 page sets the password, refuses a short one and two that
// differ, and on another machine asks for it.
func TestSyncPasswordPage(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	a := syncMachine(t, "")
	a.set.OrderConfirm.SkipBuy = true
	share(a, dir)
	ta := syncPageOf(t, a)
	shot(t, ta, "sync-password")
	click(t, ta, "开始同步账号和密钥")
	if !ta.HasText("同步密码至少 8 个字符") {
		t.Fatalf("no password was taken: %v", ta.Texts())
	}
	typeInto(t, ta, "同步密码", testSyncPassword)
	click(t, ta, "开始同步账号和密钥")
	if !ta.HasText("两次输入的密码不一样") {
		t.Fatalf("a password typed once was taken: %v", ta.Texts())
	}
	typeInto(t, ta, "同步密码", testSyncPassword)
	typeInto(t, ta, "再输一次", testSyncPassword)
	click(t, ta, "开始同步账号和密钥")
	if a.syncLockNow() != syncUnlocked || !ta.HasText("更改同步密码") {
		t.Fatalf("the password was not set: %v", ta.Texts())
	}
	shot(t, ta, "sync-unlocked")
	click(t, ta, "取消")
	a.pullSync()

	b := syncMachine(t, dir)
	tb := syncPageOf(t, b)
	shot(t, tb, "sync-locked")
	typeInto(t, tb, "同步密码", testSyncPassword)
	click(t, tb, "解锁")
	if b.syncLockNow() != syncUnlocked || b.set.OrderConfirm.SkipBuy {
		t.Fatalf("unlocking: %v, changed under the dialog %v", b.syncLockNow(), b.set.OrderConfirm.SkipBuy)
	}
	click(t, tb, "取消")
	b.pullSync()
	if !b.set.OrderConfirm.SkipBuy {
		t.Fatal("the accounts did not come once the settings closed")
	}
}

// An old sealed value put back as if it were new is refused, and what is
// half typed in the settings dialog stays here until it is confirmed.
func TestSyncReplayAndHalfTyped(t *testing.T) {
	a, b, file := lockedPair(t)
	b.setSyncPassword(testSyncPassword, true)
	const key = "secret/set/oanda"
	read := func() (doc syncDoc) {
		data, _ := os.ReadFile(file)
		json.Unmarshal(data, &doc)
		return doc
	}
	old := read().Items[key]
	a.openSettings()
	a.set.Oanda.Token = "PLAIN-HALF"
	a.pullSync()
	b.pullSync()
	if b.set.Oanda.Token != "PLAIN-OANDA" {
		t.Fatalf("a token half typed went out: %q", b.set.Oanda.Token)
	}
	a.set.Oanda.Token = "PLAIN-WHOLE"
	a.closeSettings(true)
	b.pullSync()
	if b.set.Oanda.Token != "PLAIN-WHOLE" {
		t.Fatalf("the token confirmed did not come: %q", b.set.Oanda.Token)
	}
	doc := read()
	doc.Items[key] = syncItem{old.V, doc.Items[key].T + 1}
	data, _ := json.Marshal(doc)
	write(t, file, string(data))
	b.pullSync()
	if b.set.Oanda.Token != "PLAIN-WHOLE" {
		t.Fatalf("the old token put back was taken: %q", b.set.Oanda.Token)
	}
}

// A machine without the accounts, or without the password, whose setup is
// picked for everyone takes none of them from the others.
func TestSyncPickedHereLeavesAccounts(t *testing.T) {
	noSyncDelay(t)
	a, b, file := lockedPair(t)
	had := accountNames(a)
	if len(had) == 0 {
		t.Fatal("no accounts to lose")
	}
	b.stopSync()
	b.set.Watch = []string{"MINE"}
	b.chooseSyncDir(filepath.Dir(file))
	b.pickSync(pickHere)
	a.pullSync()
	if got := accountNames(a); !slices.Equal(a.set.Watch, []string{"MINE"}) || !slices.Equal(got, had) || a.syncer.err != "" {
		t.Fatalf("accounts %v, had %v, %q", got, had, a.syncer.err)
	}
	if b.setSyncPassword(testSyncPassword, true); !slices.Equal(accountNames(b), had) {
		t.Fatalf("unlocked after, it got %v of %v: %q", accountNames(b), had, b.syncer.keyErr)
	}
}
