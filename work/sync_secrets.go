package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/trading"
)

// The accounts sync too, once the user sets a sync password: exchange
// accounts with their keys, the data sources' logins, the mail account, the
// proxy, the local API, webhooks and how orders are placed. Each is an item
// under "secret/", sealed on this machine with a key made of the password,
// so that the folder, and whoever keeps it, has nothing to read. The item
// "key" says which key that is. An item deleted holds a sealed nothing, not
// a bare deletion, which anyone who can write the folder could make.

const secretPrefix, keyItem = "secret/", "key"

// syncKeyInfo is the item "key": what the password is salted with, and the
// ID of the key they make.
type syncKeyInfo struct {
	KDF  string `json:"kdf"`
	Salt []byte `json:"salt"`
	ID   string `json:"id"`
}

// syncVault is the key this machine has, kept in its credential store.
type syncVault struct {
	Info syncKeyInfo
	Key  []byte
}

const syncKDF, syncVaultName, minSyncPassword = "argon2id-3-64MiB-4", "sync-key", 8

func deriveSyncKey(password string, salt []byte) *syncVault {
	key := argon2.IDKey([]byte(password), salt, 3, 64<<10, 4, 32)
	v := &syncVault{Key: key}
	v.Info = syncKeyInfo{syncKDF, salt, v.sum([]byte("id"))}
	return v
}

func (v *syncVault) sum(data []byte) string {
	h := hmac.New(sha256.New, v.Key)
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func (v *syncVault) aead() cipher.AEAD {
	block, err := aes.NewCipher(v.Key)
	if err != nil {
		panic(err) // the key is 32 bytes
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return g
}

func sealedAs(key string, t int64) []byte { return []byte(key + "\n" + strconv.FormatInt(t, 10)) }

// seal is plain as the folder has it under key, changed at t: neither can be
// swapped for another's.
func (v *syncVault) seal(key string, t int64, plain []byte) syncItem {
	g := v.aead()
	nonce := make([]byte, g.NonceSize())
	rand.Read(nonce)
	data, _ := json.Marshal(g.Seal(nonce, nonce, plain, sealedAs(key, t)))
	return syncItem{data, t}
}

// open is what it holds, not ok when it was not sealed with this key.
func (v *syncVault) open(key string, it syncItem) (plain []byte, ok bool) {
	var data []byte
	g := v.aead()
	if json.Unmarshal(it.V, &data) != nil || len(data) < g.NonceSize() {
		return nil, false
	}
	plain, err := g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], sealedAs(key, it.T))
	return plain, err == nil
}

func (a *application) syncVaultPath() string {
	if a.file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.file), "OpenBar-sync-key")
}

// syncKey is the key this machine has, nil for none.
func (a *application) syncKey() *syncVault {
	s := &a.syncer
	if s.keyRead {
		return s.key
	}
	s.keyRead = true
	var raw string
	if vault != nil {
		raw, _ = vault.Get(syncVaultName)
	}
	if raw == "" {
		data, _ := os.ReadFile(a.syncVaultPath())
		raw = string(data)
	}
	var v syncVault
	if json.Unmarshal([]byte(raw), &v) == nil && len(v.Key) == 32 {
		s.key = &v
	}
	return s.key
}

// keepSyncKey is v kept as this machine's key, nil to forget it.
func (a *application) keepSyncKey(v *syncVault) error {
	a.syncer.key, a.syncer.keyRead = v, true
	path := a.syncVaultPath()
	if v == nil {
		if vault != nil {
			vault.Delete(syncVaultName)
		}
		if path != "" {
			os.Remove(path)
		}
		return nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if vault != nil && vault.Set(syncVaultName, string(data)) == nil {
		return nil
	}
	if path == "" {
		return nil
	}
	return writeAtomic(path, data, 0o600)
}

func keyInfoOf(items map[string]syncItem) (info syncKeyInfo, ok bool) {
	return info, json.Unmarshal(items[keyItem].V, &info) == nil && info.ID != ""
}

type syncLock int

const (
	syncNoPassword syncLock = iota // none set: accounts stay on each machine
	syncLocked                     // set on another machine, not typed here
	syncUnlocked
)

// syncLockNow is how the folder's accounts stand on this machine.
func (a *application) syncLockNow() syncLock {
	st := a.syncer.state
	if st == nil {
		return syncNoPassword
	}
	info, ok := keyInfoOf(st.Items)
	switch v := a.syncKey(); {
	case !ok:
		return syncNoPassword
	case v == nil || v.Info.ID != info.ID:
		return syncLocked
	}
	return syncUnlocked
}

// setSyncPassword seals the accounts with password: a new one, or with unlock
// the one another machine set.
func (a *application) setSyncPassword(password string, unlock bool) {
	defer a.publishUI()
	s := &a.syncer
	if s.deriving {
		return
	}
	s.keyErr, s.keyNote = "", ""
	salt := make([]byte, 16)
	rand.Read(salt)
	var want syncKeyInfo
	if unlock {
		var ok bool
		if s.state != nil {
			want, ok = keyInfoOf(s.state.Items)
		}
		if !ok || want.KDF != syncKDF {
			s.keyErr = lang.T("这个配置文件来自更新版本的 OpenBar，请先升级")
			return
		}
		salt = want.Salt
	}
	s.deriving = true
	a.spawn(func() { // a tenth of a second of work, more on a phone
		v := deriveSyncKey(password, salt)
		a.post(func() {
			defer a.publishUI()
			s.deriving = false
			if unlock && v.Info.ID != want.ID {
				s.keyErr = lang.T("同步密码不对")
				return
			}
			if err := a.keepSyncKey(v); err != nil {
				s.keyErr = err.Error()
				return
			}
			s.newKey, s.keyForm = !unlock, false
			if unlock {
				s.keyNote = lang.T("密码正确，关掉设置后账号和密钥就会同步过来")
			}
			a.pullSync()
		})
	})
}

// secretFields are the settings sealed, by item: the fields each holds.
var secretFields = map[string][]string{
	"tq": {"TqUser", "TqPass"}, "oanda": {"Oanda"}, "twelve": {"TwelveData"}, "mail": {"Mail"}, "proxy": {"Proxy"},
	"api": {"LocalAPI", "LocalAPIPort", "LocalAPIKey", "AIScripts"}, "notify": {"TradeNotify"}, "auto": {"AutoTrade"}, "confirm": {"OrderConfirm"},
}

// sealedAccount is an exchange account with the keys its own JSON leaves out.
type sealedAccount struct {
	trading.Config
	APIKey, Secret, Passphrase string
}

func (s sealedAccount) config() trading.Config {
	c := s.Config
	c.APIKey, c.Secret, c.Passphrase = s.APIKey, s.Secret, s.Passphrase
	return c
}

// sealedHook is an alert's webhook, and whether it is told by that alone,
// which an alert without its webhook must not be.
type sealedHook struct {
	URL     string
	NoToast bool `json:",omitempty"`
}

// selfProxy is whether p is one running on this machine: elsewhere the
// address would lead nowhere, and take the network with it.
func selfProxy(p proxySettings) bool {
	host := strings.Trim(strings.TrimSpace(p.Host), "[]")
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// syncAccounts are the exchange accounts saved, read once.
func (a *application) syncAccounts() ([]trading.Config, error) {
	s := &a.trading
	if s.Profiles == nil && a.tradingPath() != "" {
		profiles, err := trading.LoadConfigs(a.tradingPath(), vault)
		if err != nil {
			return nil, err
		}
		s.Profiles = profiles
	}
	return s.Profiles, nil
}

// secretsNow are the accounts as this machine has them, by item. unknown is
// whether one cannot be told now, or is this machine's own: it is neither
// sent nor taken. That a credential store does not answer must never look
// like the user having deleted an account.
func (a *application) secretsNow() (items map[string][]byte, unknown func(key string) bool) {
	items = map[string][]byte{}
	put := func(v any, parts ...string) {
		data, err := json.Marshal(v)
		if err == nil {
			items[syncKey(append([]string{"secret"}, parts...)...)] = data
		}
	}
	s := a.current()
	skip := map[string]bool{}
	for i, name := range []string{"tq", "proxy", "oanda", "twelve", "mail"} { // as vaulted has them
		skip[name] = *s.vaulted()[i].in != ""
	}
	skip["proxy"] = skip["proxy"] || selfProxy(s.Proxy)
	skip["api"] = a.mobile
	// Of the charts here. The signals' webhook is switched on by machine, as a
	// run is: with the strategy on both their charts, each would post, and
	// what trades on it would order twice.
	s.AutoTrade.Runs, s.AutoTrade.IndID, s.AutoTrade.SignalHook = nil, 0, false
	for name, fields := range secretFields {
		if skip[name] = skip[name] || a.editing; skip[name] { // half typed in the settings
			continue
		}
		held, set := map[string]any{}, false
		for _, f := range fields {
			v := reflect.ValueOf(s).FieldByName(f)
			held[f], set = v.Interface(), set || !v.IsZero()
		}
		if set {
			put(held, "set", name)
		}
	}
	for _, al := range s.Alerts {
		if al.Webhook != "" {
			put(sealedHook{al.Webhook, hookOnly(al)}, "hook", idName(al.ID))
		}
	}
	for scope, p := range s.RealStopPresets {
		if p != (realStopPreset{}) {
			put(p, "stops", scope)
		}
	}
	for scope, p := range s.RealSizePresets {
		put(p, "size", scope)
	}
	accounts, err := a.syncAccounts()
	for _, c := range accounts {
		id := trading.ProfileID(c)
		if c.Default {
			put(id, "default")
		}
		c.ID, c.Default = id, false
		put(sealedAccount{c, c.APIKey, c.Secret, c.Passphrase}, "account", id)
	}
	// The toolbar open shows its market's size and stops: no other machine
	// changes them under an order being placed.
	shown := ""
	if a.realTrade.On {
		shown = realStopScope(a.realTrade.identity)
	}
	return items, func(key string) bool {
		kind, name := splitSecret(key)
		switch kind {
		case "set":
			return skip[name]
		case "stops", "size":
			return shown != "" && name == shown
		case "account", "default":
			return err != nil
		}
		return false
	}
}

func splitSecret(key string) (kind, name string) {
	kind, name, _ = strings.Cut(strings.TrimPrefix(key, secretPrefix), "/")
	name, _ = url.PathUnescape(name)
	return kind, name
}

// mergeSecrets seals into items what changed here of the accounts since
// last, and returns what changed elsewhere, to apply: nil for one deleted.
// The first time both have one, the folder's stays.
func (a *application) mergeSecrets(v *syncVault, last *syncState, items map[string]syncItem) map[string][]byte {
	var held, seen map[string]string
	if last != nil && last.Key == v.Info.ID {
		held, seen = last.HeldSecrets, last.Seen
	}
	a.matchAccounts(v, held, items)
	now, unknown := a.secretsNow()
	keys := map[string]bool{}
	for key := range now {
		keys[key] = true
	}
	for key := range held {
		keys[key] = true
	}
	for key := range items {
		if strings.HasPrefix(key, secretPrefix) {
			keys[key] = true
		}
	}
	want := map[string][]byte{}
	at := time.Now().UnixMilli()
	for key := range keys {
		if unknown(key) {
			continue
		}
		cur, have := now[key]
		plain, ok := v.open(key, items[key])
		was, known := held[key]
		switch {
		case !known && ok && len(plain) > 0: // first met
			if !bytes.Equal(plain, cur) {
				want[key] = plain
			}
		case !known && have, known && was != sumOf(v, cur):
			items[key] = v.seal(key, max(at, items[key].T+1), cur)
		case known && ok && seen[key] != sumOf(v, plain) && !bytes.Equal(plain, cur):
			want[key] = plain
		}
	}
	return want
}

// sumOf is data's sum, "" for nothing.
func sumOf(v *syncVault, data []byte) string {
	if len(data) == 0 {
		return ""
	}
	return v.sum(data)
}

// secretSums are what st keeps of the accounts, to tell what changes next:
// what this machine has, and what the folder has that it took, which is not
// the same for one this version cannot hold.
func (a *application) secretSums(v *syncVault, last *syncState, items map[string]syncItem) (held, seen map[string]string) {
	held, seen = map[string]string{}, map[string]string{}
	now, unknown := a.secretsNow()
	for key, it := range items {
		if !strings.HasPrefix(key, secretPrefix) {
			continue
		}
		if unknown(key) {
			if last != nil && last.Key == v.Info.ID {
				if was, ok := last.HeldSecrets[key]; ok {
					held[key], seen[key] = was, last.Seen[key]
				}
			}
			continue
		}
		plain, _ := v.open(key, it)
		held[key], seen[key] = sumOf(v, now[key]), sumOf(v, plain)
	}
	return held, seen
}

// matchAccounts gives an exchange account not synced yet the ID the folder
// has it under, when the same key was typed on both machines, and one of its
// own when the folder has another account under its.
func (a *application) matchAccounts(v *syncVault, held map[string]string, items map[string]syncItem) {
	accounts, err := a.syncAccounts()
	if err != nil || len(accounts) == 0 || a.syncBusy() {
		return
	}
	theirs := map[string]trading.Config{}
	for key, it := range items {
		if kind, id := splitSecret(key); strings.HasPrefix(key, secretPrefix) && kind == "account" {
			var acct sealedAccount
			if plain, ok := v.open(key, it); ok && json.Unmarshal(plain, &acct) == nil {
				theirs[id] = acct.config()
			}
		}
	}
	same := func(x, y trading.Config) bool {
		return x.Exchange == y.Exchange && x.Market == y.Market && x.Demo == y.Demo && x.Site == y.Site && x.APIKey == y.APIKey && x.AccountID == y.AccountID
	}
	accounts = slices.Clone(accounts)
	moved := map[string]string{}
	for i, c := range accounts {
		id := trading.ProfileID(c)
		if _, ok := held[syncKey("secret", "account", id)]; ok {
			continue
		}
		if t, ok := theirs[id]; ok && same(c, t) {
			continue
		} else if ok {
			if fresh, err := trading.NewProfileID(); err == nil {
				moved[id], accounts[i].ID = fresh, fresh
			}
		}
		for tid, t := range theirs {
			if same(c, t) && !slices.ContainsFunc(accounts, func(o trading.Config) bool { return trading.ProfileID(o) == tid }) {
				moved[id], accounts[i].ID = tid, tid
				break
			}
		}
	}
	if len(moved) == 0 || a.saveAccounts(accounts) != nil {
		return
	}
	rename := func(id *string) {
		if to, ok := moved[*id]; ok {
			*id = to
		}
	}
	rename(&a.set.AutoTrade.AccountID)
	for _, r := range append([]*autoTradeRuntime{&a.autoTrade}, pointers(a.autoRuns)...) {
		if _, ok := moved[r.AccountID]; !ok || r.On {
			continue
		}
		rename(&r.AccountID)
		r.Key = autoRunKeyForAccount(r.IndID, r.Symbol, r.Interval, r.AccountID)
		if r.Edit != nil {
			edit := *r.Edit
			rename(&edit.AccountID)
			r.Edit = &edit
		}
	}
}

func pointers[T any](list []T) []*T {
	out := make([]*T, len(list))
	for i := range list {
		out[i] = &list[i]
	}
	return out
}

func (a *application) saveAccounts(accounts []trading.Config) error {
	s := &a.trading
	if path := a.tradingPath(); path != "" {
		if err := trading.SaveConfigs(path, accounts, vault); err != nil {
			return errors.New(lang.F("账户配置保存失败：%s", err))
		}
	}
	s.Profiles = accounts
	if s.Config.ID != "" { // the one the dialog showed last
		i := slices.IndexFunc(accounts, func(c trading.Config) bool { return trading.ProfileID(c) == s.Config.ID })
		if i < 0 {
			s.Config = trading.Config{}
		} else {
			s.Config = accounts[i]
		}
	}
	return nil
}

// applySecrets makes this machine have want, the accounts another changed,
// and connects with them.
func (a *application) applySecrets(want map[string][]byte) error {
	accounts, err := a.syncAccounts()
	if err != nil {
		return err
	}
	accounts = slices.Clone(accounts)
	next, trade := a.set, false
	next.Alerts = slices.Clone(next.Alerts)
	next.RealStopPresets, next.RealSizePresets = maps.Clone(next.RealStopPresets), maps.Clone(next.RealSizePresets)
	for _, key := range slices.Sorted(maps.Keys(want)) { // accounts before the default
		data := want[key]
		kind, name := splitSecret(key)
		switch kind {
		case "account":
			trade = true
			at := slices.IndexFunc(accounts, func(c trading.Config) bool { return trading.ProfileID(c) == name })
			var acct sealedAccount
			switch {
			case len(data) == 0 && at >= 0:
				accounts = slices.Delete(accounts, at, at+1)
			case len(data) == 0 || json.Unmarshal(data, &acct) != nil || acct.ID != name || acct.config().Validate() != nil:
			case at >= 0:
				c := acct.config()
				c.Default = accounts[at].Default
				accounts[at] = c
			default:
				accounts = append(accounts, acct.config())
			}
		case "default":
			trade = true
			var id string
			json.Unmarshal(data, &id)
			for i := range accounts {
				accounts[i].Default = trading.ProfileID(accounts[i]) == id
			}
		case "set":
			fields := map[string]json.RawMessage{}
			json.Unmarshal(data, &fields)
			for _, f := range secretFields[name] {
				v := reflect.New(reflect.ValueOf(next).FieldByName(f).Type())
				if fields[f] != nil && json.Unmarshal(fields[f], v.Interface()) != nil {
					continue
				}
				reflect.ValueOf(&next).Elem().FieldByName(f).Set(v.Elem())
			}
			next.AutoTrade.Runs, next.AutoTrade.IndID, next.AutoTrade.SignalHook = a.set.AutoTrade.Runs, a.set.AutoTrade.IndID, a.set.AutoTrade.SignalHook
		case "hook":
			var h sealedHook
			json.Unmarshal(data, &h)
			for i := range next.Alerts {
				if al := &next.Alerts[i]; idName(al.ID) == name {
					al.Webhook, al.WebhookErr = h.URL, ""
					al.NoToast = al.NoToast || h.NoToast
				}
			}
		case "stops":
			var p realStopPreset
			json.Unmarshal(data, &p)
			if next.RealStopPresets == nil {
				next.RealStopPresets = map[string]realStopPreset{}
			}
			next.RealStopPresets[name] = p
			if s := &a.realTrade; realStopScope(s.identity) == name { // the toolbar, closed, writes back what it last showed
				s.SL, s.TP = p.SL, p.TP
			}
		case "size":
			var p realSizePreset
			if json.Unmarshal(data, &p) != nil {
				continue
			}
			if next.RealSizePresets == nil {
				next.RealSizePresets = map[string]realSizePreset{}
			}
			next.RealSizePresets[name] = p
			if s := &a.realTrade; realStopScope(s.identity) == name {
				s.SizeMode, s.Amount, s.SizePct = p.SizeMode, p.Amount, p.SizePct
			}
		}
	}
	if _, err := next.Proxy.url(); err != nil {
		next.Proxy = a.set.Proxy
	}
	if trade {
		if err := a.saveAccounts(accounts); err != nil {
			return err
		}
	}
	was := a.set
	a.set = next
	if trade {
		a.realProfilesChanged()
	}
	if a.set.Proxy != was.Proxy {
		a.applyProxy()
		a.reconnect()
	}
	if a.set.Oanda != was.Oanda {
		a.applyOanda()
	}
	if a.set.TwelveData != was.TwelveData {
		a.applyTwelve()
	}
	if a.set.TqUser != was.TqUser || a.set.TqPass != was.TqPass {
		a.applyTq()
	}
	if a.set.LocalAPI != was.LocalAPI || a.set.LocalAPIPort != was.LocalAPIPort {
		a.syncLocalAPI()
	}
	return nil
}

// applyTq logs in to 快期 as the settings say; the charts of its markets,
// failed for the account, load again.
func (a *application) applyTq() {
	a.tq.SetLogin(a.set.TqUser, a.set.TqPass)
	for _, cl := range a.allCells() {
		if market.IsCnFuture(cl.symbol) {
			a.on(cl, func() { a.open(cl.symbol, cl.interval) })
		}
	}
}

// syncSecretsSection sets the sync password, or asks for the one another
// machine set.
func (a *application) syncSecretsSection(t *ui.Theme, k palette) {
	sy := &a.syncer
	lock := a.syncLockNow()
	setting := lock == syncNoPassword || sy.keyForm
	section(t, "账号和密钥")
	if lock == syncUnlocked && !sy.keyForm {
		sectionNote(t, "交易所账户和密钥、数据源账号、邮箱、代理、Webhook 和下单设置都在同步，内容用同步密码加密。")
		buttonsRight(func() {
			ui.Button(lang.T("更改同步密码")).OnClick(func() {
				sy.keyForm = true
				a.publishUI()
			})
		})
	} else {
		if setting {
			sectionNote(t, "设一个同步密码，交易所账户和密钥、数据源账号、邮箱、代理、Webhook 和下单设置也会同步。内容先在这台设备上加密再同步，没有密码谁也看不到。密码忘了找不回来，只能重设，重设后别的设备要重新输入。")
		} else {
			sectionNote(t, "同步来的账号和密钥已加密。输入在别的设备上设的同步密码，就会同步到这台设备。")
		}
		first, again := ui.NewSignal(""), ui.NewSignal("")
		field := func(label, key string, v *ui.Signal[string]) {
			row(label, func() {
				ui.TextInput(v).Password(true).Key(key).Label(lang.T(label)).
					Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field))
			})
		}
		field("同步密码", "sync-password", first)
		if setting {
			field("再输一次", "sync-password-again", again)
		}
		buttonsRight(func() {
			if lock == syncLocked && !sy.keyForm {
				ui.Button(lang.T("忘了密码，重设")).OnClick(func() {
					sy.keyForm, sy.keyErr = true, ""
					a.publishUI()
				})
			}
			if sy.keyForm {
				ui.Button(lang.T("取消")).Label(lang.T("不改同步密码")).OnClick(func() {
					sy.keyForm, sy.keyErr = false, ""
					a.publishUI()
				})
			}
			label := "开始同步账号和密钥"
			if !setting {
				label = "解锁"
			}
			ui.PrimaryButton(lang.T(label)).Key("sync-password-go").Disabled(sy.deriving).OnClick(func() {
				switch p := first.Peek(); {
				case setting && len([]rune(p)) < minSyncPassword:
					sy.keyErr = lang.F("同步密码至少 %d 个字符", minSyncPassword)
				case setting && p != again.Peek():
					sy.keyErr = lang.T("两次输入的密码不一样")
				default:
					a.setSyncPassword(p, !setting)
				}
				a.publishUI()
			})
		})
	}
	for _, m := range []struct {
		text  string
		color mygostyle.Color
	}{{sy.keyErr, k.down}, {sy.keyNote, t.TextMuted}} {
		if m.text != "" {
			ui.Text(m.text).Style(mygostyle.FontSize(12), mygostyle.TextColor(m.color), mygostyle.Padding(6, 0, 0, 0))
		}
	}
}
