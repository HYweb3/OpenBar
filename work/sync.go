package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"candle/lang"
)

// The sync folder, which iCloud Drive, OneDrive, Dropbox or Syncthing keeps
// alike on every machine, holds the setup as items: a market of the
// watchlist, a drawing, an alert, a note, a script are one each, stamped with
// when it last changed. A machine merges the folder's items with its own, the
// later of each winning, so that what two machines change apart is kept from
// both. An item deleted leaves its stamp behind, for the others to delete it
// too. Tabs are items as well, so every machine shows the same charts; the
// windows beside them stay each machine's own, and the accounts too, unless
// the user sets a sync password: see sync_secrets.go. A machine that joins
// shares what is there, or gives its own: see joinSync.

// syncItem is one item: its value, none once deleted, and when it changed,
// in Unix ms.
type syncItem struct {
	V json.RawMessage `json:"v,omitempty"`
	T int64           `json:"t"`
}

// syncDoc is the folder's file. Version 1 was a configBundle, the whole
// setup, which the last machine to write it won.
type syncDoc struct {
	App     string              `json:"app"`
	Version int                 `json:"version"`
	Saved   time.Time           `json:"saved"`
	Items   map[string]syncItem `json:"items"`
}

// syncState is what this machine knows of its last sync, kept beside the
// settings: the items as merged then, and the sum of each as this machine
// had it. What differs from its sum now changed here since. An item this
// version cannot hold, from a newer one, has no sum, and so is not taken for
// one deleted here. It counts only with settings of the same SyncAt: others,
// put back from a backup say, would look as if all since had been deleted.
type syncState struct {
	syncDoc
	Held map[string]string `json:"held"`
	// Key is the ID of the key HeldSecrets and Seen are of: see secretSums.
	Key         string            `json:"key,omitempty"`
	HeldSecrets map[string]string `json:"heldSecrets,omitempty"`
	Seen        map[string]string `json:"seen,omitempty"`
}

const syncFile, syncStateFile, syncVersion = "OpenBar-sync.json", "OpenBar-sync-state.json", 2

// syncDelay is how long after a change the sync folder gets it, once for
// the changes that come together; syncEvery how often it is looked at.
// Google is asked as often, less while it does not answer, up to googleRest.
// All of OpenBar shares a million units a minute there: a look costs 5, one
// at all the files, every googleList, 100.
var (
	syncDelay, syncEvery    = time.Second, 3 * time.Second
	googleEvery, googleRest = 3 * time.Second, time.Minute
	googleList              = 5 * time.Minute
)

// syncer is the state of the sync folder, and the dialogs asking for a file
// or a folder.
type syncer struct {
	watching  bool
	folder    *syncFolder
	saveFile  func(name string, data []byte) (string, error) // where an export goes, "" for none
	openFile  func() ([]byte, error)                         // what to import, nil for none
	pickDir   func() (string, error)                         // the sync folder, "" for none
	pending   bool                                           // a push waits for syncDelay
	reading   bool                                           // the folder's file is being read
	again     bool                                           // and is to be again after
	asks      bool                                           // which setup is to be everyone's: see joinSync
	asksSaved time.Time                                      // when the one that is not here was saved
	pick      string                                         // the answer, until it is done
	behind    bool                                           // the charts may not be the sync's yet
	waits     bool                                           // as they cannot change now: see keepsCharts
	mod       string                                         // the file's rev as last merged, "" to look again
	state     *syncState                                     // as last saved, nil until read
	err       string                                         // why the folder does not sync

	key      *syncVault // what the accounts are sealed with, once keyRead
	keyRead  bool
	newKey   bool // key was made here, to tell the folder
	deriving bool // from a password typed
	keyForm  bool // a new password is being typed over the one there is
	keyErr   string
	keyNote  string

	http      *http.Client
	google    googleAPI
	client    googleClient // none where hasGoogle is not
	hasGoogle bool
	drive     *googleDrive // the account signed in, once driveRead
	driveRead bool
	signedOut bool         // Google no longer takes its token
	login     *googleLogin // under way in the browser
	googleErr string       // why the last one failed
}

// syncFolder shares only the last observed timestamp with the polling goroutine.
// Changing directories retires the poller, including its timer.
type syncFolder struct {
	target string
	stop   chan struct{}
	mod    atomic.Pointer[string]
	waited time.Duration // the goroutine's
}

// syncedPrefs are the settings synced whole, by field; localLook the fields
// of the style that fit one machine's screen, which stay there.
var (
	syncedPrefs = []string{"Magnet", "StrongMagnet", "SnapIndicators", "DrawColors", "DrawDefaults", "Keys",
		"FavIntervals", "CustomIntervals", "FavKinds", "FavTools", "Sections", "WatchCols"}
	localLook = []string{"Watchlist", "WatchH", "WatchW", "WatchDetail", "WatchDetailH", "WatchFolded", "Zoom", "TabWidth"}
)

// syncKey is an item's key: what it is and its names, each escaped. All but
// the last say which list it is in.
func syncKey(parts ...string) string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = url.PathEscape(p)
	}
	return strings.Join(out, "/")
}

const orderKey, scriptPrefix, tabPrefix = "order/", "script/", "tab/"

// intervalPrefix is the items' of the bar sizes of a tab's charts, as the
// machine that changed one last has them. They are apart from the tab's, for
// a machine to open a chart new to it on: those it has keep their own.
const intervalPrefix = "interval/"

// pickHere and pickTheirs are the setups joinSync lets the user choose from.
const pickHere, pickTheirs = "here", "theirs"

// shownKey is the item of the tab shown and its active chart.
const shownKey = "shown"

type shownChart struct {
	Tab    int64
	Active int
}

// tabItem is t as its item has it: its name and the charts its layout shows,
// without their bar size, zoom or right margin, which stay each machine's own,
// or the watchlist beside them, which each machine picks.
func tabItem(t tabSettings) tabSettings {
	t.ID, t.Active, t.Deck = 0, 0, nil
	t.Charts = slices.Clone(t.Charts[:min(len(t.Charts), layoutCells(t.Layout))])
	for i := range t.Charts {
		t.Charts[i].Indicators = append([]indicator{}, t.Charts[i].Indicators...)
		t.Charts[i].Interval, t.Charts[i].Spacing, t.Charts[i].Offset = "", 0, nil
	}
	return t
}

// intervalsOf are the bar sizes of t's charts, as their item has them.
func intervalsOf(t tabSettings) (out []string) {
	for _, cs := range t.Charts[:min(len(t.Charts), layoutCells(t.Layout))] {
		out = append(out, cs.Interval)
	}
	return out
}

func ofTabs(key string) bool {
	return strings.HasPrefix(key, tabPrefix) || strings.HasPrefix(key, intervalPrefix) || key == orderKey+"tab" || key == shownKey
}

// tabsIn are the tabs items hold, in their order.
func tabsIn(items map[string]syncItem) (out []tabSettings) {
	var order []string
	json.Unmarshal(items[orderKey+"tab"].V, &order)
	for key, it := range items {
		name, ok := strings.CutPrefix(key, tabPrefix)
		id, err := strconv.ParseInt(name, 10, 64)
		var t tabSettings
		if !ok || it.V == nil || err != nil || json.Unmarshal(it.V, &t) != nil {
			continue
		}
		t.ID = id
		var ivs []string
		json.Unmarshal(items[intervalPrefix+name].V, &ivs)
		for i := range t.Charts[:min(len(t.Charts), len(ivs))] {
			t.Charts[i].Interval = ivs[i]
		}
		t.fix()
		out = append(out, t)
	}
	place := func(t tabSettings) int {
		if i := slices.Index(order, idName(t.ID)); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortFunc(out, func(x, y tabSettings) int { return cmp.Or(cmp.Compare(place(x), place(y)), cmp.Compare(x.ID, y.ID)) })
	return out
}

// syncItems are the items s holds, by key.
func syncItems(s settings) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	var failed error
	put := func(key string, v any) {
		data, err := json.Marshal(v)
		if err != nil {
			failed = err
		}
		out[key] = data
	}
	order := func(list string, names []string) {
		if len(names) > 1 {
			put(orderKey+list, names)
		}
	}
	each := func(names []string, v any, list ...string) {
		for _, n := range names {
			put(syncKey(append(slices.Clone(list), n)...), v)
		}
		order(syncKey(list...), names)
	}

	each(s.Watch, true, "watch")
	for sym, f := range s.Flags {
		put(syncKey("flag", sym), f)
	}
	var decks []string
	for _, d := range s.WatchDecks {
		decks = append(decks, d.Name)
		var groups []string
		for _, g := range d.Groups {
			groups = append(groups, g.Name)
			each(g.Symbols, true, "sym", d.Name, g.Name)
		}
		each(groups, true, "group", d.Name)
	}
	each(decks, true, "deck")
	for sym, ds := range s.Drawings {
		var ids []string
		for _, d := range ds {
			ids = append(ids, idName(d.ID))
			put(syncKey("draw", sym, idName(d.ID)), d)
		}
		order(syncKey("draw", sym), ids)
	}
	var alerts []string
	for _, al := range withoutWebhooks(s.Alerts) {
		al.LastBarT, al.Met = 0, false // where this machine's watching is at
		alerts = append(alerts, idName(al.ID))
		put(syncKey("alert", idName(al.ID)), al)
	}
	order("alert", alerts)
	for sym, ns := range s.Notes {
		var ids []string
		for _, n := range ns {
			ids = append(ids, idName(n.ID))
			put(syncKey("note", sym, idName(n.ID)), n)
		}
		order(syncKey("note", sym), ids)
	}
	var names []string
	for _, t := range s.Templates {
		names = append(names, t.Name)
		put(syncKey("template", t.Name), t)
	}
	order("template", names)
	names = nil
	for _, w := range s.Workspaces {
		names = append(names, w.Name)
		put(syncKey("workspace", w.Name), w)
	}
	order("workspace", names)
	names = nil
	for i, t := range tabsOf(s) {
		names = append(names, idName(t.ID))
		put(tabPrefix+idName(t.ID), tabItem(t))
		put(intervalPrefix+idName(t.ID), intervalsOf(t))
		if i == s.Tab {
			put(shownKey, shownChart{t.ID, s.Active})
		}
	}
	order("tab", names)

	prefs, look, err := syncFields(s)
	for _, f := range syncedPrefs {
		if v, ok := prefs[f]; ok {
			out[syncKey("pref", f)] = v
		}
	}
	for f, v := range look {
		if !slices.Contains(localLook, f) {
			out[syncKey("look", f)] = v
		}
	}
	return out, errors.Join(failed, err)
}

func idName(id int64) string { return strconv.FormatInt(id, 10) }

// syncFields are s's fields as its file has them, and those of its style.
func syncFields(s settings) (all, look map[string]json.RawMessage, err error) {
	data, err := json.Marshal(s)
	if err == nil {
		err = json.Unmarshal(data, &all)
	}
	if err == nil {
		err = json.Unmarshal(all["Chart"], &look)
	}
	return all, look, err
}

// withSynced is s holding what items has in place of its own, made to fit as
// the settings file is when read.
func withSynced(s settings, items map[string]syncItem) (settings, error) {
	type named struct {
		name string
		syncItem
	}
	lists := map[string][]named{}
	for key, it := range items {
		if i := strings.LastIndexByte(key, '/'); i >= 0 && it.V != nil && !strings.HasPrefix(key, orderKey) {
			if name, err := url.PathUnescape(key[i+1:]); err == nil {
				lists[key[:i]] = append(lists[key[:i]], named{name, it})
			}
		}
	}
	for list, l := range lists {
		var order []string
		json.Unmarshal(items[orderKey+list].V, &order)
		place := make(map[string]int, len(order))
		for i, n := range order {
			place[n] = i
		}
		at := func(n named) int { // those the order does not know go last, the oldest first
			if i, ok := place[n.name]; ok {
				return i
			}
			return len(order)
		}
		slices.SortFunc(l, func(x, y named) int {
			if c := at(x) - at(y); c != 0 {
				return c
			}
			if x.T != y.T {
				return int(min(max(x.T-y.T, -1), 1))
			}
			return strings.Compare(x.name, y.name)
		})
	}
	names := func(parts ...string) (out []string) {
		for _, n := range lists[syncKey(parts...)] {
			out = append(out, n.name)
		}
		return out
	}

	own := s
	s.Watch, s.Flags, s.WatchDecks = names("watch"), nil, nil
	for _, n := range lists["flag"] {
		var f string
		if json.Unmarshal(n.V, &f) == nil {
			if s.Flags == nil {
				s.Flags = map[string]string{}
			}
			s.Flags[n.name] = f
		}
	}
	for _, name := range names("deck") {
		d := watchDeck{Name: name}
		if i := slices.IndexFunc(own.WatchDecks, func(o watchDeck) bool { return o.Name == name }); i >= 0 {
			d.Folded = own.WatchDecks[i].Folded
		}
		for _, g := range names("group", name) {
			d.Groups = append(d.Groups, watchGroup{Name: g, Symbols: names("sym", name, g)})
		}
		s.WatchDecks = append(s.WatchDecks, d)
	}
	s.Drawings, s.Notes = map[string][]drawing{}, map[string][]chartNote{}
	s.Alerts, s.Templates, s.Workspaces = nil, nil, nil
	for list, l := range lists {
		kind, sym, _ := strings.Cut(list, "/")
		sym, _ = url.PathUnescape(sym)
		for _, n := range l {
			switch kind {
			case "draw":
				s.Drawings[sym] = appendItem(s.Drawings[sym], n.V)
			case "note":
				s.Notes[sym] = appendItem(s.Notes[sym], n.V)
			case "alert":
				s.Alerts = appendItem(s.Alerts, n.V)
			case "template":
				s.Templates = appendItem(s.Templates, n.V)
			case "workspace":
				s.Workspaces = appendItem(s.Workspaces, n.V)
			}
		}
	}
	for i := range s.Alerts { // what this machine's have beside the items
		al := &s.Alerts[i]
		if j := slices.IndexFunc(own.Alerts, func(o priceAlert) bool { return o.ID == al.ID }); j >= 0 {
			o := own.Alerts[j]
			al.LastBarT, al.Met, al.Webhook, al.WebhookErr = o.LastBarT, o.Met, o.Webhook, o.WebhookErr
			al.NoToast = al.NoToast || al.NoDesktop && hookOnly(o)
		}
	}

	all, look, err := syncFields(s)
	if err != nil {
		return own, err
	}
	set := func(m map[string]json.RawMessage, f, key string) {
		if v := items[key].V; v != nil {
			m[f] = v
		} else {
			delete(m, f) // the default
		}
	}
	for _, f := range syncedPrefs {
		set(all, f, syncKey("pref", f))
	}
	for _, f := range slices.Collect(maps.Keys(look)) {
		if !slices.Contains(localLook, f) {
			delete(look, f)
		}
	}
	for _, n := range lists["look"] {
		if !slices.Contains(localLook, n.name) {
			look[n.name] = n.V
		}
	}
	if all["Chart"], err = json.Marshal(look); err != nil {
		return own, err
	}
	data, err := json.Marshal(all)
	if err != nil {
		return own, err
	}
	fixed, out := parseSettings(data), own
	from, to := reflect.ValueOf(fixed), reflect.ValueOf(&out).Elem()
	for _, f := range append([]string{"Watch", "Flags", "WatchDecks", "Drawings", "Alerts", "Notes", "Templates", "Workspaces", "Chart"}, syncedPrefs...) {
		to.FieldByName(f).Set(from.FieldByName(f))
	}
	for sym, ds := range out.Drawings { // the toolbar of one selected points into its slice
		if sameJSON(ds, own.Drawings[sym]) {
			out.Drawings[sym] = own.Drawings[sym]
		}
	}
	if !slices.ContainsFunc(out.WatchDecks, func(d watchDeck) bool { return d.Name == out.ActiveDeck }) {
		out.ActiveDeck = ""
	}
	if !slices.ContainsFunc(out.Workspaces, func(w workspace) bool { return w.Name == out.Workspace }) {
		out.Workspace = ""
	}
	return out, nil
}

func sameJSON(x, y any) bool {
	a, _ := json.Marshal(x)
	b, _ := json.Marshal(y)
	return bytes.Equal(a, b)
}

// appendItem is list with the item v holds, or without one that does not read.
func appendItem[T any](list []T, v json.RawMessage) []T {
	var x T
	if json.Unmarshal(v, &x) != nil {
		return list
	}
	return append(list, x)
}

// syncNow are the items of the setup as it is, its scripts among them.
func (a *application) syncNow() (map[string]json.RawMessage, error) {
	items, err := syncItems(a.current())
	if dir := a.indicatorsDir(); dir != "" {
		files, _ := readScripts(dir, nil)
		for p, f := range files {
			items[syncKey("script", filepath.Base(p))], _ = json.Marshal(f.src)
		}
	}
	return items, err
}

// scriptGone is whether the script file name was deleted, not one the
// folder could not give just now.
func (a *application) scriptGone(name string) bool {
	dir := a.indicatorsDir()
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return false
	}
	_, err := os.Lstat(filepath.Join(dir, name))
	return errors.Is(err, fs.ErrNotExist)
}

func syncSum(v json.RawMessage) string {
	sum := sha256.Sum256(v)
	return hex.EncodeToString(sum[:8])
}

// changedSince are the items of the last sync with what changed here since,
// now holding what the setup does.
func (a *application) changedSince(last *syncState, now map[string]json.RawMessage) map[string]syncItem {
	out := maps.Clone(last.Items)
	at := time.Now().UnixMilli()
	stamp := func(key string, v json.RawMessage) { // later than what it replaces, by any clock
		out[key] = syncItem{v, max(at, out[key].T+1)}
	}
	for key, v := range now {
		if last.Held[key] != syncSum(v) {
			stamp(key, v)
		}
	}
	for key := range last.Held {
		if _, ok := now[key]; ok || out[key].V == nil {
			continue
		}
		if name, ok := strings.CutPrefix(key, scriptPrefix); ok {
			if name, err := url.PathUnescape(name); err != nil || !a.scriptGone(name) {
				continue
			}
		}
		stamp(key, nil)
	}
	return out
}

// joining are this machine's items where the state of its last sync is lost,
// so that nothing tells what changed: both sides' are kept. Of one that
// both have, theirs stays, unless this machine wrote the folder last (ours).
// What is only the default here adds nothing. One they deleted goes here
// too when that was after since, this machine's last sync.
func joining(now map[string]json.RawMessage, theirs map[string]syncItem, since time.Time, ours bool) map[string]syncItem {
	out := map[string]syncItem{}
	defaults, _ := syncItems(defaultSettings())
	at := time.Now().UnixMilli()
	for key, v := range now {
		it, known := theirs[key]
		switch {
		case known && it.V != nil && !ours, known && bytes.Equal(it.V, v):
			continue
		case known && it.V == nil && !since.IsZero() && it.T > since.UnixMilli():
			continue
		case !known && len(theirs) > 0 && bytes.Equal(defaults[key], v):
			continue
		}
		out[key] = syncItem{v, max(at, it.T+1)}
	}
	return out
}

// overriding are theirs made what this machine has, all of it changed now:
// what is only theirs is deleted. The accounts, sealed, are left alone.
func overriding(now map[string]json.RawMessage, theirs map[string]syncItem) map[string]syncItem {
	out := maps.Clone(theirs)
	at := time.Now().UnixMilli()
	for key, it := range theirs {
		if _, ok := now[key]; !ok && it.V != nil && key != keyItem && !strings.HasPrefix(key, secretPrefix) {
			out[key] = syncItem{nil, max(at, it.T+1)}
		}
	}
	for key, v := range now {
		if it, ok := theirs[key]; !ok || !bytes.Equal(it.V, v) {
			out[key] = syncItem{v, max(at, it.T+1)}
		}
	}
	return out
}

// mergeItems has the later of each item, whichever side has it.
func mergeItems(x, y map[string]syncItem) map[string]syncItem {
	out := maps.Clone(x)
	for key, it := range y {
		if was, ok := out[key]; !ok || it.T > was.T || it.T == was.T && bytes.Compare(it.V, was.V) > 0 {
			out[key] = it
		}
	}
	return out
}

func sameItems(x, y map[string]syncItem) bool {
	return maps.EqualFunc(x, y, func(a, b syncItem) bool { return a.T == b.T && bytes.Equal(a.V, b.V) })
}

// parseSync reads the folder's file. legacy is one from before items: its
// setup as items of when it was saved.
func parseSync(data []byte) (doc syncDoc, legacy bool, err error) {
	var head struct{ Version int }
	json.Unmarshal(data, &head)
	if head.Version == bundleVersion {
		b, s, err := parseBundle(data)
		if err != nil {
			return doc, true, err
		}
		items, err := syncItems(s)
		for name, src := range b.Scripts {
			items[syncKey("script", name)], _ = json.Marshal(src)
		}
		doc.Saved, doc.Items = b.Saved, map[string]syncItem{}
		for key, v := range items {
			doc.Items[key] = syncItem{v, b.Saved.UnixMilli()}
		}
		return doc, true, err
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.App != bundleApp {
		return doc, false, errors.New(lang.T("这不是 OpenBar 的配置文件"))
	}
	if doc.Version != syncVersion {
		return doc, false, errors.New(lang.T("这个配置文件来自更新版本的 OpenBar，请先升级"))
	}
	for key := range doc.Items {
		if name, ok := strings.CutPrefix(key, scriptPrefix); ok {
			if name, err := url.PathUnescape(name); err != nil || !scriptFileName(name) {
				return doc, false, errors.New(lang.F("配置文件里的脚本名不对：%s", name))
			}
		}
	}
	return doc, false, nil
}

func (a *application) syncStatePath() string {
	if a.file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.file), syncStateFile)
}

// lastSync is the state of the last sync, nil when there is none or it is
// not that of these settings.
func (a *application) lastSync() *syncState {
	if a.syncer.state == nil {
		if data, err := os.ReadFile(a.syncStatePath()); err == nil {
			var st syncState
			if json.Unmarshal(data, &st) == nil && st.Version == syncVersion {
				a.syncer.state = &st
			}
		}
	}
	if st := a.syncer.state; st != nil && !a.set.SyncAt.IsZero() && st.Saved.Equal(a.set.SyncAt) {
		return st
	}
	return nil
}

// syncBusy is whether the user is in the middle of something a change from
// another machine would pull from under them.
func (a *application) syncBusy() bool {
	return a.modalOpen() || a.typing() || a.trading.Busy || a.autoWriteBusy() || a.drag != dragNone || a.creating != nil
}

// A syncStore holds the sync's file: a folder's, or Google Drive's. rev is
// what the file's version is told by, "" for no file.
type syncStore interface {
	rev() (string, error)
	read() (data []byte, rev string, err error)
	write(data []byte) (rev string, err error)
}

// folderStore is a sync folder.
type folderStore string

func (d folderStore) path() string { return filepath.Join(string(d), syncFile) }

func (d folderStore) rev() (string, error) {
	info, err := os.Stat(d.path())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return strconv.FormatInt(info.ModTime().UnixNano(), 10), nil
}

func (d folderStore) read() ([]byte, string, error) {
	rev, err := d.rev() // before the data: a change between the two is read again
	if err != nil || rev == "" {
		return nil, "", err
	}
	data, err := os.ReadFile(d.path())
	return data, rev, err
}

func (d folderStore) write(data []byte) (string, error) {
	if err := writeAtomic(d.path(), data, 0o644); err != nil {
		return "", err
	}
	return d.rev()
}

// syncTarget is where the setup syncs: a folder, googleTarget, or "".
func (a *application) syncTarget() string { return cmp.Or(a.set.SyncTo, a.set.SyncDir) }

// syncStoreOf is target's store, nil when signed out of Google.
func (a *application) syncStoreOf(target string) syncStore {
	if target != googleTarget {
		return folderStore(target)
	}
	if g := a.googleAccount(); g != nil && !a.syncer.signedOut {
		return g
	}
	return nil
}

// chooseSyncDir syncs the setup through dir.
func (a *application) chooseSyncDir(dir string) {
	a.syncer.err = ""
	if err := usableDir(dir); err != nil {
		a.syncer.err = err.Error()
		return
	}
	a.keepGoogle(nil)
	a.startSync(dir)
}

// startSync syncs the setup through target from now on. What it already
// holds, from another machine, or what is here becomes both's (joinSync).
func (a *application) startSync(target string) {
	a.set.SyncTo, a.set.SyncDir, a.set.SyncAt = "", target, time.Time{}
	if target == googleTarget {
		a.set.SyncTo, a.set.SyncDir = googleTarget, ""
	}
	a.syncer.err, a.syncer.mod, a.syncer.asks, a.syncer.pick, a.syncer.signedOut = "", "", false, "", false
	a.syncer.unwatch() // another account's, maybe
	a.updateSyncWatch()
	a.pullSync()
}

// firstSync is whether this machine is yet to share the setup of its target,
// charts and all: from then on there is one, whichever machine changes it.
func (a *application) firstSync() bool {
	last := a.lastSync()
	return a.set.SyncAt.IsZero() || last != nil && last.Held[shownKey] == ""
}

// ownSetup is whether this machine has something of its own that theirs would
// take the place of: a new install has not.
func (a *application) ownSetup(theirs map[string]syncItem) bool {
	now, err := a.syncNow()
	defaults, _ := syncItems(defaultSettings())
	for key, v := range now {
		if !strings.HasPrefix(key, intervalPrefix) && !bytes.Equal(v, theirs[key].V) && !bytes.Equal(v, defaults[key]) {
			return true
		}
	}
	for key := range defaults {
		if _, ok := now[key]; !ok && theirs[key].V != nil { // taken out here
			return true
		}
	}
	return err != nil
}

// joinSync shares the setup data holds, this machine's first: where it has its
// own the user is asked, once, which of the two it is to be. The other is
// kept in a backup. It returns what takeSynced does.
func (a *application) joinSync(rev string, data []byte) []byte {
	sy := &a.syncer
	theirs, _, err := parseSync(data)
	if err != nil {
		a.dropTarget()
		sy.err = lang.F("同步文件 %s 读不出来：%s", syncFile, err)
		return nil
	}
	if sy.asks || sy.pick == "" && a.ownSetup(theirs.Items) {
		if a.dialog {
			a.closeSettings(false)
		}
		a.setPopup(&a.accountMenu, false)
		sy.asks, sy.asksSaved, sy.mod = true, theirs.Saved, rev
		return nil
	}
	if a.dialog {
		a.closeSettings(false)
	}
	if a.syncBusy() {
		sy.mod = ""
		return nil
	}
	var backup, said string
	if sy.pick == pickHere {
		backup, said = a.keepSynced(theirs.Items), "所有设备都会用这台的配置，原来那份备份在 %s"
	} else {
		backup, said = a.backup(), "已换成另一份配置，原来的备份在 %s"
	}
	out := a.takeSynced(rev, data)
	if a.syncLockNow() == syncLocked {
		defer a.notify(lang.T("账号和密钥已加密，在「设置 › 同步」输入同步密码后才会同步过来"), "")
	}
	if sy.err != "" {
		a.notify(sy.err, "")
		return out
	}
	asked := sy.pick != ""
	sy.pick = ""
	if asked && backup != "" {
		a.notify(lang.F(said, backup), "")
	}
	return out
}

// pickSync is the user's answer to joinSync.
func (a *application) pickSync(pick string) {
	a.syncer.asks, a.syncer.pick = false, pick
	a.pullSync()
	a.publishUI()
}

func (a *application) dropTarget() {
	a.keepGoogle(nil)
	a.set.SyncTo, a.set.SyncDir, a.set.SyncAt = "", "", time.Time{}
	a.syncer.asks, a.syncer.pick = false, ""
	a.updateSyncWatch()
}

func (a *application) stopSync() {
	a.dropTarget()
	a.syncer.err, a.syncer.state, a.syncer.mod = "", nil, ""
	a.syncer.newKey, a.syncer.keyForm, a.syncer.keyErr, a.syncer.keyNote = false, false, "", ""
	a.syncer.googleErr, a.syncer.signedOut = "", false
	a.syncer.behind, a.syncer.waits = false, false
	a.keepSyncKey(nil)
	if path := a.syncStatePath(); path != "" {
		os.Remove(path)
	}
	a.save()
}

// pushSoon syncs the setup syncDelay after it changed.
func (a *application) pushSoon() {
	if a.syncTarget() == "" || a.syncer.pending {
		return
	}
	a.syncer.pending = true
	a.spawn(func() {
		time.Sleep(syncDelay)
		a.post(func() {
			a.syncer.pending = false
			a.pullSync()
		})
	})
}

// watchSync looks at the sync folder every syncEvery while OpenBar runs.
func (a *application) watchSync() {
	a.syncer.watching, a.syncer.behind = true, true // closed before its charts could change, maybe
	a.updateSyncWatch()
}

func (s *syncer) unwatch() {
	if s.folder != nil {
		close(s.folder.stop)
		s.folder = nil
	}
}

func (a *application) updateSyncWatch() {
	s := &a.syncer
	if !s.watching {
		return
	}
	target := a.syncTarget()
	if s.folder != nil && s.folder.target != target {
		s.unwatch()
		s.mod = ""
	}
	if target == "" {
		return
	}
	mod := s.mod
	if s.behind { // look again until the charts can change
		mod = ""
	}
	if s.folder != nil {
		s.folder.mod.Store(&mod)
		return
	}
	store := a.syncStoreOf(target)
	if store == nil {
		return
	}
	folder := &syncFolder{target: target, stop: make(chan struct{})}
	folder.mod.Store(&mod)
	s.folder = folder
	every, most := syncEvery, syncEvery
	if target == googleTarget {
		every, most = googleEvery, googleRest
	}
	go func() {
		wait := every
		t := time.NewTimer(wait)
		defer t.Stop()
		for {
			select {
			case <-folder.stop:
				return
			case <-t.C:
			}
			rev, err := store.rev()
			if wait = every; err != nil {
				wait = min(max(2*wait, folder.waited*2), most)
			}
			folder.waited = wait
			t.Reset(wait)
			if err == nil && rev != "" && rev == *folder.mod.Load() {
				continue
			}
			a.post(func() {
				if s.folder == folder {
					a.pullSync()
				}
			})
		}
	}()
}

// pullSync reads the sync's file, away from the window, merges it with the
// setup and writes it what it lacks. A file gone is written again. Asked for
// while one is under way, it goes again after.
func (a *application) pullSync() {
	s := &a.syncer
	target := a.syncTarget()
	if target == "" {
		return
	}
	if s.reading {
		s.again = true
		return
	}
	store := a.syncStoreOf(target)
	if store == nil {
		s.err = lang.T("谷歌登录已失效，请重新登录")
		return
	}
	s.reading = true
	done := func() {
		s.reading = false
		a.updateSyncWatch()
		a.publishUI()
		if s.again {
			s.again = false
			a.pullSync()
		}
	}
	failed := func(what string, err error) {
		s.mod = ""
		if s.signedOut = errors.Is(err, errGoogleSignedOut); s.signedOut {
			s.err = googleTrouble(err)
			s.unwatch()
			return
		}
		s.err = lang.F(what, err)
	}
	a.spawn(func() {
		data, rev, err := store.read()
		a.post(func() {
			var out []byte
			switch {
			case target != a.syncTarget():
				s.again = true
			case err != nil:
				failed("同步读取失败：%s", err)
			case data != nil && a.firstSync():
				out = a.joinSync(rev, data)
			default:
				out = a.takeSynced(rev, data)
			}
			if out == nil {
				done()
				return
			}
			a.spawn(func() {
				rev, err := store.write(out)
				a.post(func() {
					if target == a.syncTarget() {
						if err != nil {
							failed("同步写入失败：%s", err)
						} else {
							s.mod = rev
						}
					}
					done()
				})
			})
		})
	})
}

// takeSynced merges data, the sync's file as of mod, nil for none, with the
// setup, and returns the file to write, nil when it lacks nothing. A change from another
// machine waits while the user is busy: the file counts as unseen, and the
// next look comes back to it.
func (a *application) takeSynced(mod string, data []byte) (out []byte) {
	var theirs syncDoc
	var legacy bool
	if data != nil {
		var err error
		if theirs, legacy, err = parseSync(data); err != nil {
			a.syncer.err, a.syncer.mod = lang.F("同步文件 %s 读不出来：%s", syncFile, err), mod
			return nil
		}
	}
	first, last := a.firstSync(), a.lastSync()
	if first {
		last = nil
	}
	if last == nil && len(theirs.Items) > 0 {
		if a.syncBusy() {
			a.syncer.mod = ""
			return nil
		}
	}
	now, err := a.syncNow()
	if err != nil {
		a.syncer.err = err.Error()
		return nil
	}
	var mine, merged map[string]syncItem
	var take bool
	if a.syncer.pick == pickHere && data != nil {
		mine = overriding(now, theirs.Items)
		merged = mine
	} else if first && len(theirs.Items) > 0 {
		mine, take = map[string]syncItem{}, true
		if len(tabsIn(theirs.Items)) == 0 { // a version's from before tabs were items
			mine = joining(now, theirs.Items, time.Time{}, false)
			maps.DeleteFunc(mine, func(key string, _ syncItem) bool { return !ofTabs(key) })
		}
		merged = mergeItems(mine, theirs.Items)
	} else if last == nil {
		mine = joining(now, theirs.Items, a.set.SyncAt, legacy && theirs.Saved.Equal(a.set.SyncAt))
		merged = mergeItems(mine, theirs.Items)
		take = len(theirs.Items) > 0
	} else {
		mine = a.changedSince(last, now)
		if legacy { // from a machine yet to be updated: only what it adds
			maps.DeleteFunc(theirs.Items, func(key string, _ syncItem) bool { _, ok := mine[key]; return ok })
		}
		merged = mergeItems(mine, theirs.Items)
		for key, it := range merged {
			take = take || !strings.HasPrefix(key, intervalPrefix) && !bytes.Equal(it.V, mine[key].V)
		}
	}
	if a.syncer.behind {
		a.syncer.waits = a.keepsCharts(tabsIn(merged), merged)
		take = take || !a.syncer.waits
	}
	key := a.syncKey()
	if key != nil {
		if info, ok := keyInfoOf(merged); !ok || a.syncer.newKey && info.ID != key.Info.ID {
			v, _ := json.Marshal(key.Info)
			merged[keyItem] = syncItem{v, max(time.Now().UnixMilli(), merged[keyItem].T+1)}
		} else if info.ID != key.Info.ID {
			key = nil // another machine changed the password
		}
	}
	var want map[string][]byte
	if key != nil {
		want = a.mergeSecrets(key, last, merged)
	}
	if (take || len(want) > 0) && a.syncBusy() {
		a.syncer.mod = ""
		return nil
	}
	if take {
		if err := a.applySynced(merged); err != nil {
			a.syncer.err = err.Error()
			return nil
		}
	}
	if len(want) > 0 {
		if err := a.applySecrets(want); err != nil {
			a.syncer.err = err.Error()
			return nil
		}
		a.syncer.keyNote, take = "", true
	}
	if take {
		if now, err = a.syncNow(); err != nil {
			a.syncer.err = err.Error()
			return nil
		}
	}

	doc := syncDoc{App: bundleApp, Version: syncVersion, Saved: theirs.Saved, Items: merged}
	a.syncer.err, a.syncer.mod = "", mod
	if data == nil || legacy || !sameItems(merged, theirs.Items) {
		doc.Saved = time.Now().UTC()
		if out, err = json.Marshal(doc); err != nil {
			a.syncer.err = err.Error()
			return nil
		}
	}
	st := &syncState{syncDoc: doc, Held: make(map[string]string, len(now))}
	for key, v := range now {
		st.Held[key] = syncSum(v)
	}
	if key != nil {
		a.syncer.newKey = false
		st.Key = key.Info.ID
		st.HeldSecrets, st.Seen = a.secretSums(key, last, merged)
	}
	if last != nil && last.Key == st.Key && maps.Equal(st.HeldSecrets, last.HeldSecrets) && maps.Equal(st.Seen, last.Seen) && doc.Saved.Equal(last.Saved) && sameItems(merged, last.Items) && maps.Equal(st.Held, last.Held) {
		return out
	}
	a.syncer.state = st
	if path := a.syncStatePath(); path != "" {
		if data, err := json.Marshal(st); err == nil { // lost, the next start joins the folder anew
			writeAtomic(path, data, 0o600)
		}
	}
	a.set.SyncAt = doc.Saved
	if take {
		a.save()
	} else {
		saveSettings(a.file, a.current()) // not save, which would sync again
		a.publishUI()
	}
	return out
}

// forgetDrawings drops the chart's undo steps and its selection, its
// market's drawings having come from elsewhere: a step back would undo what
// the other machine did, and the selected one's toolbar edits the old list.
func (a *application) forgetDrawings() {
	a.undo, a.redo, a.lastEdit, a.sel = nil, nil, "", 0
}

// applySynced makes the setup hold items.
func (a *application) applySynced(items map[string]syncItem) error {
	next, err := withSynced(a.set, items)
	if err != nil {
		return err
	}
	if err := a.applyScripts(items); err != nil {
		return err
	}
	before, was := a.quotedSymbols(), a.set
	a.set = next
	if a.set.Chart.Theme != was.Chart.Theme {
		applyTheme(a.set.Chart.Theme)
	}
	for _, c := range a.allCells() {
		if !sameJSON(was.Drawings[c.symbol], a.set.Drawings[c.symbol]) {
			a.on(c, a.forgetDrawings)
		}
	}
	a.fixTabDecks("", "") // a list may be gone
	a.in(a.mainWindow(), func() { a.syncer.waits = a.applyTabs(items) })
	a.syncer.behind = a.syncer.waits
	a.nextID = max(a.nextID, maxDrawingID(a.set.Drawings, a.set.Alerts))
	a.alertID, a.noteID = max(a.alertID, maxAlertID(a.set.Alerts)), max(a.noteID, maxNoteID(a.set.Notes))
	if a.stopWatch != nil && !slices.Equal(before, a.quotedSymbols()) {
		a.watchQuotes()
	}
	return nil
}

// applyTabs makes the tabs those of items, and reports whether they are to
// wait instead: see keepsCharts. Charts that stay on their market keep their
// bars and their view, the others their bar size, zoom and right margin; on
// a machine that joins, the bar sizes are the items'.
func (a *application) applyTabs(items map[string]syncItem) (wait bool) {
	joins := a.firstSync()
	next := tabsIn(items)
	if len(next) == 0 {
		return false
	}
	if a.keepsCharts(next, items) {
		return true
	}
	a.captureTab()
	was := a.tabs[a.set.Tab]
	at, active := shownIn(next, items, was)
	oldLayout, oldSplits, oldCells := was.Layout, was.Splits, len(a.cells)
	a.opening = true
	var tabs []*tab
	for _, ts := range next {
		i := slices.IndexFunc(a.tabs, func(t *tab) bool { return t.ID == ts.ID })
		if i < 0 {
			ts.Deck = was.Deck
			t := &tab{tabSettings: ts}
			for _, cs := range ts.Charts {
				t.cells = append(t.cells, newCell(cloneChart(cs), a.set.Chart))
			}
			tabs = append(tabs, t)
			continue
		}
		t := a.tabs[i]
		shown := min(len(t.cells), layoutCells(t.Layout))
		for j, cs := range ts.Charts {
			if j < len(t.cells) {
				kept := t.cells[j].saved()
				if !joins {
					cs.Interval = kept.Interval
				}
				cs.Spacing, cs.Offset = kept.Spacing, kept.Offset
				ts.Charts[j].Interval, ts.Charts[j].Spacing, ts.Charts[j].Offset = cs.Interval, cs.Spacing, cs.Offset
			}
			fresh := newCell(cloneChart(cs), a.set.Chart)
			if j >= len(t.cells) {
				t.cells = append(t.cells, fresh)
				continue
			}
			c := t.cells[j]
			moved := c.symbol != cs.Symbol || c.interval != cs.Interval
			if !moved && sameJSON(c.saved(), fresh.saved()) {
				continue
			}
			if moved && (t != was || j >= shown) { // opened once it shows
				a.on(c, a.park)
				t.cells[j] = fresh
				continue
			}
			a.on(c, func() {
				a.stopCompares()
				c.indicators, c.compares = fresh.indicators, fresh.compares
				c.indCollapsed, c.compareAutoPct = fresh.indCollapsed, fresh.compareAutoPct
				clear(a.series)
				clear(a.paneViews)
				if moved {
					a.open(cs.Symbol, cs.Interval)
				} else if t == was {
					a.loadCompares()
				}
			})
		}
		for j := len(ts.Charts); j < shown; j++ {
			a.on(t.cells[j], func() {
				a.park()
				a.bars = nil // loaded again when it shows
			})
		}
		ts.Active, ts.Deck = min(t.Active, len(ts.Charts)-1), t.Deck
		if ts.Name == nil { // from a version without names
			ts.Name = t.Name
		}
		t.tabSettings = ts
		tabs = append(tabs, t)
	}
	for _, t := range a.tabs {
		if !slices.Contains(tabs, t) {
			for _, c := range t.cells {
				a.on(c, a.park)
			}
		}
	}
	a.tabs, a.set.Tabs = tabs, nil
	for _, t := range tabs {
		a.set.Tabs = append(a.set.Tabs, t.tabSettings)
	}
	t := tabs[at]
	t.Active = active
	if t == was && t.Layout == oldLayout && len(t.cells) == oldCells && sameJSON(t.Splits, oldSplits) {
		a.set.Tab, a.set.Sync = at, t.Sync
		a.setActive(active)
	} else {
		a.showCaptured(at)
		a.phoneOneChart()
	}
	a.opening = false
	return false
}

// shownIn is which of next items show and its active chart, else the one
// shown here, was, or the first.
func shownIn(next []tabSettings, items map[string]syncItem, was *tab) (at, active int) {
	var s shownChart
	json.Unmarshal(items[shownKey].V, &s)
	at = slices.IndexFunc(next, func(t tabSettings) bool { return t.ID == s.Tab })
	if at < 0 {
		s.Active = was.Active
		at = max(slices.IndexFunc(next, func(t tabSettings) bool { return t.ID == was.ID }), 0)
	}
	return at, min(max(s.Active, 0), len(next[at].Charts)-1)
}

// keepsCharts is whether the charts here stay as they are for now, though
// next differs: a replay is on, a strategy trades by itself, or the order bar
// is open and another market would come under it. So they do where a strategy
// picked to trade would become another under the same ID.
func (a *application) keepsCharts(next []tabSettings, items map[string]syncItem) bool {
	if len(next) == 0 {
		return false
	}
	main := a.mainWindow()
	cur := a.current()
	same := len(next) == len(cur.Tabs)
	charts := func(t tabSettings) tabSettings { // a name changes none
		t.Name = nil
		return tabItem(t)
	}
	joins := a.firstSync() // and takes their bar sizes
	for i := range next {
		same = same && next[i].ID == cur.Tabs[i].ID && sameJSON(charts(next[i]), charts(cur.Tabs[i])) &&
			(!joins || slices.Equal(intervalsOf(next[i]), intervalsOf(cur.Tabs[i])))
	}
	at, active := shownIn(next, items, a.tabs[a.set.Tab])
	if same && at == a.set.Tab && active == main.active {
		return false
	}
	if len(a.runningAutoRuns()) > 0 || slices.ContainsFunc(a.allCells(), func(c *cell) bool { return c.replay.active || c.replay.picking }) ||
		a.realTrade.On && next[at].Charts[active].Symbol != main.cells[main.active].symbol {
		return true
	}
	picked := map[int64]bool{a.set.AutoTrade.IndID: true}
	for _, run := range a.allAutoRuns() {
		picked[run.IndID] = true
	}
	for _, t := range next {
		i := slices.IndexFunc(cur.Tabs, func(o tabSettings) bool { return o.ID == t.ID })
		if i < 0 {
			continue
		}
		for j, cs := range t.Charts[:min(len(t.Charts), len(cur.Tabs[i].Charts))] {
			for _, x := range cur.Tabs[i].Charts[j].Indicators {
				k, _ := kindOf(x.Kind)
				if picked[x.ID] && strategyKindUsable(k) && slices.ContainsFunc(cs.Indicators, func(y indicator) bool { return y.ID == x.ID && y.Kind != x.Kind }) {
					return true
				}
			}
		}
	}
	return false
}

// keepSynced writes the setup items hold beside the settings, as a file 导入
// takes, before this machine's replaces it everywhere, and returns where.
func (a *application) keepSynced(items map[string]syncItem) string {
	if a.file == "" {
		return ""
	}
	s, err := withSynced(a.set, items)
	if tabs := tabsIn(items); len(tabs) > 0 {
		s.Layout, s.Charts, s.Active, s.Sync = tabs[0].Layout, tabs[0].Charts, 0, tabs[0].Sync
	}
	b := configBundle{App: bundleApp, Version: bundleVersion, Saved: time.Now().UTC(), Scripts: map[string]string{}}
	if err == nil {
		b.Settings, err = json.Marshal(machineOwn(s, settings{}))
	}
	for key, it := range items {
		var src string
		if name, ok := strings.CutPrefix(key, scriptPrefix); ok && json.Unmarshal(it.V, &src) == nil {
			if name, err := url.PathUnescape(name); err == nil {
				b.Scripts[name] = src
			}
		}
	}
	data, err2 := json.MarshalIndent(b, "", "  ")
	path := filepath.Join(filepath.Dir(a.file), "OpenBar-synced-backup.json")
	if err = errors.Join(err, err2); err == nil {
		err = writeAtomic(path, data, 0o600)
	}
	if err != nil {
		return ""
	}
	return path
}

// applyScripts makes the scripts' folder hold items' scripts. One deleted
// elsewhere goes to the folder's backup folder.
func (a *application) applyScripts(items map[string]syncItem) error {
	dir := a.indicatorsDir()
	if dir == "" {
		return nil
	}
	here, _ := readScripts(dir, nil)
	changed := false
	for key, it := range items {
		name, ok := strings.CutPrefix(key, scriptPrefix)
		if !ok {
			continue
		}
		name, err := url.PathUnescape(name)
		if err != nil {
			continue
		}
		path := filepath.Join(dir, name)
		f, have := here[path]
		if it.V == nil {
			if !have {
				continue
			}
			kept := strings.TrimSuffix(name, filepath.Ext(name)) + " " + time.Now().Format("20060102-150405.000000") + ".pine"
			if err := keepBackup(filepath.Join(dir, backupDir, kept), []byte(f.src)); err != nil {
				return err
			}
			if err := os.Remove(path); err != nil {
				return err
			}
			changed = true
			continue
		}
		var src string
		if json.Unmarshal(it.V, &src) != nil || have && src == f.src {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := writeAtomic(path, []byte(src), 0o644); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		files, _ := readScripts(dir, nil)
		a.takeScripts(files, true)
	}
	return nil
}

// idEpoch is what the IDs' milliseconds count from.
var idEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

// nextID is an ID after last, for a drawing, an alert or a note: the time
// and 12 random bits, so that two machines that sync do not give two things
// the same. It stays under 2^53, which JavaScript reads exactly.
func nextID(last int64) int64 {
	id := max(time.Now().UnixMilli()-idEpoch, 0)<<12 | rand.Int64N(1<<12)
	if id <= last && last < math.MaxInt64>>11 { // a clock behind, or the same millisecond
		id = last + 1 + rand.Int64N(1<<12)
	}
	return id
}
