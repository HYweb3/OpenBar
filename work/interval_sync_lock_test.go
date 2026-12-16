package main

import (
	"slices"
	"testing"

	"candle/lang"
)

// The lock beside the star is the top-bar shortcut for Sync.Interval: the
// same flag the layout menu's "周期同步" checkbox drives and the workspaces
// and tabs save. It must sit right after the star, toggle that flag, make a
// locked layout follow the active chart's interval, and remember the state
// with a template.

func TestIntervalSyncLockBesideStar(t *testing.T) {
	a := testApp() // BTCUSDT is watched, so the star shows "移出自选"
	tt := newTester(a, true)
	star := findBounds(t, tt, "将当前品种移出自选")
	lock := findBounds(t, tt, "锁定周期同步")
	if lock.X < star.X+star.W || lock.X-star.X-star.W > 12 || lock.Y < star.Y || lock.Y+lock.H > star.Y+star.H {
		t.Fatalf("interval sync lock %v is not beside the watch star %v", lock, star)
	}
}

func TestIntervalSyncLockTogglesFlag(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	if a.set.Sync.Interval {
		t.Fatal("interval sync starts locked")
	}
	click(t, tt, "锁定周期同步")
	if !a.set.Sync.Interval || !tt.HasText("解锁周期同步") {
		t.Fatalf("lock did not arm Sync.Interval (%v) or relabel the button", a.set.Sync.Interval)
	}
	click(t, tt, "解锁周期同步")
	if a.set.Sync.Interval || !tt.HasText("锁定周期同步") {
		t.Fatal("unlock did not disarm Sync.Interval or relabel the button")
	}
}

// Locking from the top bar behaves like the layout menu's checkbox: it
// brings the other charts onto the active chart's interval at once, and a
// later interval change on any chart carries the rest with it.
func TestIntervalSyncLockSyncsChartIntervals(t *testing.T) {
	a := layoutApp("3h", [2]string{"ETHUSDT", "5m"}, [2]string{"SOLUSDT", "1d"})
	if got := symbols(a); !slices.Equal(got, []string{"BTCUSDT 1h", "ETHUSDT 5m", "SOLUSDT 1d"}) {
		t.Fatalf("unsynced before lock: %v", got)
	}
	tt := newTester(a, true)
	click(t, tt, "锁定周期同步")
	if got := symbols(a); !slices.Equal(got, []string{"BTCUSDT 1h", "ETHUSDT 1h", "SOLUSDT 1h"}) {
		t.Fatalf("lock did not bring the others onto the active interval: %v", got)
	}
	a.setActive(1)
	a.openSynced(a.symbol, "15m")
	if got := symbols(a); !slices.Equal(got, []string{"BTCUSDT 15m", "ETHUSDT 15m", "SOLUSDT 15m"}) {
		t.Fatalf("interval change on a non-active chart did not sync the rest: %v", got)
	}
	tt.Frame()
	tt.Frame()
	click(t, tt, "解锁周期同步")
	a.setActive(2)
	a.openSynced(a.symbol, "4h")
	if got := symbols(a); !slices.Equal(got, []string{"BTCUSDT 15m", "ETHUSDT 15m", "SOLUSDT 4h"}) {
		t.Fatalf("unlocked charts should keep their own interval: %v", got)
	}
}

// The lock state is the workspace's Sync flag: saving a template keeps it,
// loading the template restores it, and switching to an unlocked template
// clears it. The tab stores the same flag.
func TestIntervalSyncLockSavedWithTemplate(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	click(t, tt, "锁定周期同步")
	if !a.set.Sync.Interval {
		t.Fatal("lock not armed before saving")
	}
	a.saveWorkspace("locked")
	if w, ok := a.workspaceNamed("locked"); !ok || !w.Sync.Interval {
		t.Fatalf("template did not keep the lock: %+v", w)
	}

	click(t, tt, "解锁周期同步")
	if a.set.Sync.Interval {
		t.Fatal("unlock failed")
	}
	a.saveWorkspace("unlocked")
	if w, ok := a.workspaceNamed("unlocked"); !ok || w.Sync.Interval {
		t.Fatalf("template did not keep the unlock: %+v", w)
	}

	a.loadWorkspaceFirst(t, "locked")
	if !a.set.Sync.Interval || !tt.HasText("解锁周期同步") {
		t.Fatalf("loading the locked template did not restore the lock (%v)", a.set.Sync.Interval)
	}
	a.loadWorkspaceFirst(t, "unlocked")
	if a.set.Sync.Interval || !tt.HasText("锁定周期同步") {
		t.Fatal("loading the unlocked template did not restore the unlock")
	}
}

// Helpers kept local so the production workspace code stays untouched.
func (a *application) workspaceNamed(name string) (workspace, bool) {
	for _, w := range a.set.Workspaces {
		if w.Name == name {
			return w, true
		}
	}
	return workspace{}, false
}

func (a *application) loadWorkspaceFirst(t *testing.T, name string) {
	t.Helper()
	w, ok := a.workspaceNamed(name)
	if !ok {
		t.Fatalf("no template named %q", name)
	}
	a.loadWorkspace(w)
}

// The English labels and tips must be complete for the new controls.
func TestIntervalSyncLockEnglish(t *testing.T) {
	prev := lang.English()
	defer func() {
		if prev {
			lang.Set("en")
		} else {
			lang.Set("zh")
		}
	}()
	lang.Set("en")
	if got := lang.T("锁定周期同步"); got == "锁定周期同步" || got == "" {
		t.Fatalf("no English for the lock label: %q", got)
	}
	if got := lang.T("解锁周期同步"); got == "解锁周期同步" || got == "" {
		t.Fatalf("no English for the unlock label: %q", got)
	}
}
