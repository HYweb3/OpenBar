package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const klineRemovalGrace = 24 * time.Hour

type klineCacheIdentity struct{ Source, Market, Symbol string }
type klineCacheTicket struct{ Symbol, Group uint64 }
type klineCacheEntry struct {
	Identity klineCacheIdentity
	Deadline time.Time
}
type klineCacheMetadata struct {
	Version int
	Entries []klineCacheEntry
	Removed map[string]time.Time
}
type klineCachePolicy struct {
	root       string
	members    map[string]bool
	entries    map[klineCacheIdentity]klineCacheEntry
	removed    map[string]time.Time
	symbols    map[string]uint64
	groups     map[klineCacheIdentity]uint64
	now        func() time.Time
	err        error
	loadFailed bool
}
type klineCacheRow struct {
	Identity  klineCacheIdentity
	Bytes     int64
	Intervals []string
	Watched   bool
	Deadline  time.Time
}

func (k klineCacheKey) group() klineCacheIdentity {
	return klineCacheIdentity{k.Source, k.Market, k.Symbol}
}
func (id klineCacheIdentity) dir(root string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir((klineCacheKey{Source: id.Source, Market: id.Market, Symbol: id.Symbol, Interval: "1m", Profile: "default"}).path(root))))
}
func (c *klineCache) nowLocked() time.Time {
	if c.policy.now != nil {
		return c.policy.now().UTC()
	}
	return time.Now().UTC()
}

// Reject links and junctions in every existing component, including the root.
func safeKlinePath(root, path string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("cache path outside root")
	}
	for p := path; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil && info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return fmt.Errorf("cache link refused: %s", p)
		}
		if p == root {
			break
		}
	}
	return nil
}

func (c *klineCache) configure(root string, members map[string]bool) {
	c.disk.Lock()
	defer c.disk.Unlock()
	if c.policy.root != root || c.policy.entries == nil {
		now := c.policy.now
		c.policy = klineCachePolicy{root: root, members: map[string]bool{}, entries: map[klineCacheIdentity]klineCacheEntry{}, removed: map[string]time.Time{}, symbols: map[string]uint64{}, groups: map[klineCacheIdentity]uint64{}, now: now, loadFailed: true}
		if err := safeKlinePath(root, filepath.Join(root, "policy.json")); err != nil {
			c.policy.err = err
			return
		}
		data, err := os.ReadFile(filepath.Join(root, "policy.json"))
		if err == nil {
			var meta klineCacheMetadata
			if json.Unmarshal(data, &meta) != nil || meta.Version != 1 {
				c.policy.err = errors.New("invalid Kline cache policy metadata")
				return
			}
			for _, e := range meta.Entries {
				if e.Identity.Source == "" || e.Identity.Market == "" || e.Identity.Symbol == "" || (!e.Deadline.IsZero() && e.Deadline.Year() < 2000) {
					c.policy.err = errors.New("invalid Kline cache deadline or identity")
					return
				}
				if _, exists := c.policy.entries[e.Identity]; exists {
					c.policy.err = errors.New("duplicate Kline cache identity")
					return
				}
				c.policy.entries[e.Identity] = e
			}
			for sym, deadline := range meta.Removed {
				if sym == "" || deadline.IsZero() || deadline.Year() < 2000 {
					c.policy.err = errors.New("invalid Kline cache removal deadline")
					return
				}
				c.policy.removed[sym] = deadline
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			c.policy.err = err
			return
		}
		c.policy.loadFailed = false
	}
	p := &c.policy
	changed := false
	now := c.nowLocked()
	for sym := range p.members {
		if !members[sym] {
			p.symbols[sym]++
			p.removed[sym] = now.Add(klineRemovalGrace)
			changed = true
		}
	}
	for sym := range members {
		if _, ok := p.removed[sym]; ok {
			delete(p.removed, sym)
			changed = true
		}
	}
	p.members = members
	for id, e := range p.entries {
		deadline := e.Deadline
		if members[id.Symbol] {
			e.Deadline = time.Time{}
		} else if d, ok := p.removed[id.Symbol]; ok {
			e.Deadline = d
		} else if e.Deadline.IsZero() {
			e.Deadline = now.Add(klineRemovalGrace)
			p.removed[id.Symbol] = e.Deadline
		}
		if !e.Deadline.Equal(deadline) {
			p.entries[id] = e
			changed = true
		}
	}
	if changed || p.err != nil && !p.loadFailed {
		c.persistLocked()
	}
}

func (c *klineCache) persistLocked() bool {
	if c.policy.loadFailed {
		return false
	}
	meta := klineCacheMetadata{Version: 1, Removed: c.policy.removed}
	for _, e := range c.policy.entries {
		meta.Entries = append(meta.Entries, e)
	}
	slices.SortFunc(meta.Entries, func(a, b klineCacheEntry) int { return strings.Compare(a.Identity.dir(""), b.Identity.dir("")) })
	data, err := json.Marshal(meta)
	if err == nil {
		err = safeKlinePath(c.policy.root, filepath.Join(c.policy.root, "policy.json"))
	}
	if err == nil {
		err = atomicKlineWrite(filepath.Join(c.policy.root, "policy.json"), data)
	}
	c.policy.err = err
	return err == nil
}

func (c *klineCache) admitLocked(id klineCacheIdentity) bool {
	if c.policy.err != nil || c.policy.entries == nil {
		return false
	}
	if _, ok := c.policy.entries[id]; ok {
		return true
	}
	e := klineCacheEntry{Identity: id}
	if !c.policy.members[id.Symbol] {
		e.Deadline = c.policy.removed[id.Symbol]
		if e.Deadline.IsZero() {
			e.Deadline = c.nowLocked().Add(klineRemovalGrace)
			c.policy.removed[id.Symbol] = e.Deadline
		}
	}
	c.policy.entries[id] = e
	return c.persistLocked()
}

func (c *klineCache) ticket(id klineCacheIdentity) klineCacheTicket {
	c.disk.Lock()
	defer c.disk.Unlock()
	return klineCacheTicket{c.policy.symbols[id.Symbol], c.policy.groups[id]}
}
func (c *klineCache) ticketValidLocked(id klineCacheIdentity, t klineCacheTicket) bool {
	return t.Symbol == c.policy.symbols[id.Symbol] && t.Group == c.policy.groups[id]
}
func (f *cachedBarFeed) read(key klineCacheKey) (klineSnapshot, bool) {
	c := f.cache
	c.disk.Lock()
	id := key.group()
	if !c.ticketValidLocked(id, f.ticket) || c.policy.err != nil {
		c.disk.Unlock()
		return klineSnapshot{}, false
	}
	file := key.path(f.root)
	if err := safeKlinePath(f.root, file); err != nil {
		c.policy.err = err
		c.disk.Unlock()
		return klineSnapshot{}, false
	}
	if _, err := os.Stat(file); err != nil {
		c.disk.Unlock()
		return klineSnapshot{}, false
	}
	if c.policy.entries != nil {
		if !c.admitLocked(id) {
			c.disk.Unlock()
			return klineSnapshot{}, false
		}
		e := c.policy.entries[id]
		if !c.policy.members[id.Symbol] && !e.Deadline.IsZero() && !c.nowLocked().Before(e.Deadline) {
			c.disk.Unlock()
			return klineSnapshot{}, false
		}
	}
	trim := c.policy.members[id.Symbol]
	c.disk.Unlock()
	snapshot, ok := c.readLocked(file, key, false)
	var data []byte
	if info, err := os.Stat(file); ok && trim && err == nil && info.Size() > c.maxBytes() {
		bounded, encoded, err := boundedKlineSnapshot(snapshot, c.maxBytes())
		if err == nil {
			snapshot, data = bounded, encoded
		}
	}
	c.disk.Lock()
	defer c.disk.Unlock()
	deadline := c.policy.entries[id].Deadline
	if !c.ticketValidLocked(id, f.ticket) || c.policy.err != nil || !c.policy.members[id.Symbol] && !deadline.IsZero() && !c.nowLocked().Before(deadline) {
		return klineSnapshot{}, false
	}
	if data != nil && c.policy.members[id.Symbol] && int64(len(data)) <= c.maxBytes() {
		c.writeLocked(file, snapshot, data)
	}
	if ok {
		c.markKnown(file)
	}
	return snapshot, ok
}

func (c *klineCache) forgetLocked(id klineCacheIdentity) {
	dir := id.dir(c.policy.root) + string(filepath.Separator)
	c.mu.Lock()
	defer c.mu.Unlock()
	for file := range c.known {
		if strings.HasPrefix(file, dir) {
			delete(c.known, file)
		}
	}
	if c.recent != nil && strings.HasPrefix(c.recent.file, dir) {
		c.recent = nil
	}
}

func (c *klineCache) removeLocked(id klineCacheIdentity) error {
	dir := id.dir(c.policy.root)
	if err := safeKlinePath(c.policy.root, dir); err != nil {
		return err
	}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return fmt.Errorf("cache link refused: %s", path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.forgetLocked(id)
	return os.RemoveAll(dir)
}
func (c *klineCache) clear(id klineCacheIdentity) error {
	c.disk.Lock()
	defer c.disk.Unlock()
	if c.policy.entries == nil {
		return errors.New("cache not initialized")
	}
	c.policy.groups[id]++
	return c.removeLocked(id)
}

// Inventory reads run outside the lifecycle lock. Only metadata transitions and
// deletion take it; cleanup rechecks the current membership immediately before deleting.
func (c *klineCache) scan() ([]klineCacheRow, error) {
	c.disk.Lock()
	root := c.policy.root
	known := map[string]klineCacheIdentity{}
	for id := range c.policy.entries {
		known[id.dir(root)] = id
	}
	policyErr := c.policy.err
	c.disk.Unlock()
	if root == "" {
		return nil, nil
	}
	if err := safeKlinePath(root, root); err != nil {
		return nil, err
	}
	rows := map[klineCacheIdentity]*klineCacheRow{}
	var problems []error
	if policyErr != nil {
		problems = append(problems, policyErr)
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			problems = append(problems, err)
			return nil
		}
		if d.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			problems = append(problems, fmt.Errorf("cache link refused: %s", path))
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || d.Name() != "data.json" {
			return nil
		}
		dir := filepath.Dir(filepath.Dir(filepath.Dir(path)))
		id, exists := known[dir]
		interval := filepath.Base(filepath.Dir(filepath.Dir(path)))
		if !exists {
			file, err := os.Open(path)
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					problems = append(problems, err)
				}
				return nil
			}
			var header struct {
				Version int
				Key     klineCacheKey
			}
			err = json.NewDecoder(file).Decode(&header)
			file.Close()
			if err != nil || header.Version != klineCacheVersion || filepath.Clean(header.Key.path(root)) != filepath.Clean(path) || header.Key.Source == "" || header.Key.Market == "" || header.Key.Symbol == "" {
				problems = append(problems, fmt.Errorf("invalid Kline cache file: %s", path))
				return nil
			}
			id = header.Key.group()
			known[dir] = id
		}
		info, err := d.Info()
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				problems = append(problems, err)
			}
			return nil
		}
		r := rows[id]
		if r == nil {
			r = &klineCacheRow{Identity: id}
			rows[id] = r
		}
		r.Bytes += info.Size()
		if !slices.Contains(r.Intervals, interval) {
			r.Intervals = append(r.Intervals, interval)
		}
		return nil
	})
	if err != nil {
		problems = append(problems, err)
	}
	c.disk.Lock()
	for id, r := range rows {
		if c.policy.err == nil {
			c.admitLocked(id)
		}
		r.Watched = c.policy.members[id.Symbol]
		r.Deadline = c.policy.entries[id].Deadline
	}
	if c.policy.err != nil && policyErr == nil {
		problems = append(problems, c.policy.err)
	}
	c.disk.Unlock()
	if err := c.cleanup(); err != nil {
		problems = append(problems, err)
	}
	var result []klineCacheRow
	for id, r := range rows {
		if _, err := os.Lstat(id.dir(root)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		slices.Sort(r.Intervals)
		result = append(result, *r)
	}
	slices.SortFunc(result, func(a, b klineCacheRow) int {
		return strings.Compare(a.Identity.Symbol+"/"+a.Identity.Source+"/"+a.Identity.Market, b.Identity.Symbol+"/"+b.Identity.Source+"/"+b.Identity.Market)
	})
	return result, errors.Join(problems...)
}

func (c *klineCache) cleanup() error {
	c.disk.Lock()
	if c.policy.err != nil && !c.policy.loadFailed {
		c.persistLocked()
	}
	if c.policy.err != nil {
		err := c.policy.err
		c.disk.Unlock()
		return err
	}
	ids := make([]klineCacheIdentity, 0, len(c.policy.entries))
	for id := range c.policy.entries {
		ids = append(ids, id)
	}
	c.disk.Unlock()
	var problems []error
	for _, id := range ids {
		c.disk.Lock()
		p := &c.policy
		e := p.entries[id]
		if p.err != nil {
			problems = append(problems, p.err)
			c.disk.Unlock()
			break
		}
		if !p.members[id.Symbol] && !e.Deadline.IsZero() && !c.nowLocked().Before(e.Deadline) {
			if err := c.removeLocked(id); err != nil {
				problems = append(problems, err)
			}
		}
		c.disk.Unlock()
	}
	return errors.Join(problems...)
}

func (a *application) syncKlinePolicy() {
	if a.icons.dir == "" {
		return
	}
	members := map[string]bool{}
	for _, sym := range a.set.Watch {
		members[sym] = true
	}
	for _, deck := range a.set.WatchDecks {
		for _, group := range deck.Groups {
			for _, sym := range group.Symbols {
				members[sym] = true
			}
		}
	}
	a.klines.configure(filepath.Join(a.icons.dir, "klines"), members)
}
func (c *klineCache) maintain(ctx context.Context, ticks <-chan time.Time) {
	c.scan()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				return
			}
			c.cleanup()
		}
	}
}
func (a *application) startKlineCache() {
	a.syncKlinePolicy()
	ctx, cancel := context.WithCancel(context.Background())
	a.stopKlineCache = cancel
	a.spawn(func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		a.klines.maintain(ctx, ticker.C)
	})
}
