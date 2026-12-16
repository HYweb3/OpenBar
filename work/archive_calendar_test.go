package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// openArchiveRecords opens the auto-trade dialog on its records tab, with a
// set of dated archives on disk, and returns the tester plus the app.
func openArchiveRecords(t *testing.T, archives map[string]int) (*application, *ui.Tester) {
	t.Helper()
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.autoOrdersLoaded, a.autoOrders = true, datedAutoOrders("2026-12-16", 2)
	a.saveAutoOrders()
	for day, n := range archives {
		if err := a.writeAutoArchive(day, datedAutoOrders(day, n)); err != nil {
			t.Fatal(err)
		}
	}
	a.autoState().Dialog = true
	a.autoTab = 2
	return a, newTester(a, true)
}

// The calendar button sits in the archive row and opens a month grid that can
// reach dates older than the eight shortcut buttons. Picking such a date must
// swap the table rows to that archive without touching the active journal.
func TestArchiveCalendarPicksOlderSavedDate(t *testing.T) {
	a, tt := openArchiveRecords(t, map[string]int{
		"2026-12-01": 1, "2026-12-02": 1, "2026-12-03": 1, "2026-12-04": 1, "2026-12-05": 1,
		"2026-12-06": 1, "2026-12-07": 1, "2026-12-08": 1, "2026-12-09": 1, "2026-12-10": 1,
	})
	_ = a
	// 12-01 is the tenth archive, beyond the eight shortcuts: no element
	// labeled with its full date exists until the calendar opens.
	if _, ok := tt.Find("2026-12-01"); ok {
		t.Fatal("oldest archive unexpectedly has a shortcut button")
	}
	click(t, tt, "打开日历选择历史日期")
	if !tt.HasText("2026 年 12 月") {
		t.Fatalf("calendar month not shown: %v", tt.Texts())
	}
	if _, ok := tt.Find("2026-12-01"); !ok {
		t.Fatalf("saved older day missing from calendar: %v", tt.Texts())
	}
	click(t, tt, "2026-12-01")
	if a.autoArchiveDate != "2026-12-01" {
		t.Fatalf("archive date = %q, want 2026-12-01", a.autoArchiveDate)
	}
	if a.autoArchiveCalOpen {
		t.Fatal("calendar stayed open after picking a date")
	}
	if len(a.autoArchiveOrders) != 1 {
		t.Fatalf("archive rows = %d, want 1", len(a.autoArchiveOrders))
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "2026-12-01 存档") {
		t.Fatalf("archive view did not repaint: %v", tt.Texts())
	}
	// The active journal is untouched.
	if len(a.autoOrders) != 2 {
		t.Fatalf("active journal changed: %d rows", len(a.autoOrders))
	}
}

// Days without an archive are shown in the grid but carry no labeled button,
// so a user can never select a date with no saved records.
func TestArchiveCalendarEmptyDaysAreInert(t *testing.T) {
	a, tt := openArchiveRecords(t, map[string]int{"2026-12-08": 2})
	click(t, tt, "打开日历选择历史日期")
	if _, ok := tt.Find("2026-12-08"); !ok {
		t.Fatal("saved day has no button")
	}
	if _, ok := tt.Find("2026-12-09"); ok {
		t.Fatal("an unsaved day was given a selectable button")
	}
	if a.autoArchiveDate != "" {
		t.Fatalf("opening the calendar changed the archive date: %q", a.autoArchiveDate)
	}
}

// Arrow buttons move one month at a time; a saved day in another month becomes
// selectable after navigating there.
func TestArchiveCalendarMonthNavigation(t *testing.T) {
	a, tt := openArchiveRecords(t, map[string]int{
		"2026-11-15": 1,
		"2026-12-02": 1, "2026-12-03": 1, "2026-12-04": 1, "2026-12-05": 1, "2026-12-06": 1,
		"2026-12-07": 1, "2026-12-08": 1, "2026-12-09": 1, "2026-12-10": 1,
	})
	click(t, tt, "打开日历选择历史日期")
	if !tt.HasText("2026 年 12 月") {
		t.Fatalf("calendar did not open on the newest archive month: %v", tt.Texts())
	}
	if _, ok := tt.Find("2026-11-15"); ok {
		t.Fatal("previous month's day visible before navigating")
	}
	click(t, tt, "上个月")
	if !tt.HasText("2026 年 11 月") {
		t.Fatalf("previous month not shown: %v", tt.Texts())
	}
	if _, ok := tt.Find("2026-11-15"); !ok {
		t.Fatalf("saved day missing after navigating: %v", tt.Texts())
	}
	click(t, tt, "2026-11-15")
	if a.autoArchiveDate != "2026-11-15" {
		t.Fatalf("archive date = %q, want 2026-11-15", a.autoArchiveDate)
	}
}

// In English mode the calendar's month, weekdays and navigation are translated.
func TestArchiveCalendarEnglishTexts(t *testing.T) {
	prev := lang.English()
	lang.Set("en")
	defer lang.Set(map[bool]string{true: "en", false: "zh"}[prev])

	_, tt := openArchiveRecords(t, map[string]int{"2026-12-08": 1})
	click(t, tt, "Open the calendar to pick a historical date")
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "2026 / 12") {
		t.Fatalf("English month label missing: %v", tt.Texts())
	}
	if !strings.Contains(texts, "Mo") {
		t.Fatalf("English weekday header missing: %v", tt.Texts())
	}
	click(t, tt, "Previous month")
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "2026 / 11") {
		t.Fatalf("English navigation missing: %v", tt.Texts())
	}
}
