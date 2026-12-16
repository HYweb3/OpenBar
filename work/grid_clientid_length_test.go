package main

import (
	"strconv"
	"strings"
	"testing"
)

// The grid client id embeds the rung price in the slot (e.g. "b3686"). Before
// the fixed-width seq encoding, gridSeqFromClientID scanned every trailing
// digit, so seq=7 on slot b3686 read back as 36867. Each restart inflated seq
// ~5000x until the id passed 32 chars and validateOrder rejected every grid
// order with "Client ID must be 1 to 32 alphanumeric characters". These tests
// pin the round-trip so a restart can never inflate the counter again, and
// check the X field separators are readable and venue-safe.

func TestGridSeqFixedWidthRoundTrip(t *testing.T) {
	task := "gdnlbzvfgr5fs"
	slots := []string{"a", "t", "h", "base", "b3681", "b3686", "s3697", "s3700", "b3", "s123456"}
	seqs := []int{0, 1, 7, 42, 999, 1000, 123456}
	for _, slot := range slots {
		for _, seq := range seqs {
			cid := gridClientID(task+gridIDSep+slot, seq)
			if len(cid) > 32 {
				t.Fatalf("cid %q len=%d > 32", cid, len(cid))
			}
			if strings.IndexFunc(cid, func(r rune) bool {
				return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'))
			}) >= 0 {
				t.Fatalf("cid %q is not alphanumeric", cid)
			}
			if got := gridSeqFromClientID(cid); got != seq {
				t.Fatalf("slot=%q seq=%d cid=%q parsed seq=%d", slot, seq, cid, got)
			}
		}
	}
}

// A restart replaying the current journal must not grow seq. The rung price
// digits stay in the slot; only the fixed-width suffix is read as the counter.
func TestGridSeqRestartDoesNotInflate(t *testing.T) {
	task := "gdnlbzvfgr5fs"
	seq := 1
	for i := 0; i < 200; i++ {
		slot := "b3686"
		if i%2 == 1 {
			slot = "s3697"
		}
		cid := gridClientID(task+gridIDSep+slot, seq)
		parsed := gridSeqFromClientID(cid)
		if parsed != seq {
			t.Fatalf("iteration %d: cid=%q seq=%d parsed=%d (inflated)", i, cid, seq, parsed)
		}
		if len(cid) > 32 {
			t.Fatalf("iteration %d: cid=%q len=%d > 32", i, cid, len(cid))
		}
		seq = parsed + 1
	}
	if seq != 201 {
		t.Fatalf("seq drifted to %d after 200 restarts, want 201", seq)
	}
}

// Legacy variable-width ids from before the fixed-width fix are still readable,
// but an already-inflated id (the 16-digit seq seen in the production journal)
// is capped to zero instead of seeding another oversized sequence.
func TestGridSeqLegacyInflatedIDIsCapped(t *testing.T) {
	if got := gridSeqFromClientID("obgb17"); got != 17 {
		t.Fatalf("legacy short id seq=%d, want 17", got)
	}
	inflated := "obggdnlbzvfgr5fsb36863703372037266985"
	if got := gridSeqFromClientID(inflated); got > gridSeqMax {
		t.Fatalf("inflated id seeded seq=%d above cap", got)
	}
	// A new id generated from the recovered seq always fits the venue limit.
	cid := gridClientID("gdnlbzvfgr5fs"+gridIDSep+"b3686", gridSeqFromClientID(inflated)+1)
	if len(cid) > 32 {
		t.Fatalf("recovered cid %q len=%d > 32", cid, len(cid))
	}
}

// Uppercase X separates the fields: obg<taskID>X<slot>X<seq>. Every other
// character is lowercase/digit, so X is unambiguous. This test pins the exact
// wire format (audit readability) and that a price-bearing slot never bleeds
// into the counter, including at the 32-char ceiling.
func TestGridClientIDFieldSeparators(t *testing.T) {
	cases := []struct {
		// slotArg is exactly what gridNewClientID passes to gridClientID:
		// taskID+X+slot for a named task, plain slot for the main task.
		slotArg string
		seq     int
		want    string
		seps    int
	}{
		{"gdnlbzvfgr5fs" + gridIDSep + "b3686", 267029, "obggdnlbzvfgr5fsXb3686X267029", 2},
		{"gdnlbzvfgr5fs" + gridIDSep + "s3700", 267030, "obggdnlbzvfgr5fsXs3700X267030", 2},
		{"gdnlbzvfgr5fs" + gridIDSep + "t", 267031, "obggdnlbzvfgr5fsXtX267031", 2},
		{"base", 613790, "obgbaseX613790", 1},
		{"gdnlbzvfgr5fs" + gridIDSep + "bm108000", 999999, "obggdnlbzvfgr5fsXbm108000X999999", 2},
	}
	for _, c := range cases {
		got := gridClientID(c.slotArg, c.seq)
		if got != c.want {
			t.Fatalf("slotArg=%q seq=%d: got %q want %q", c.slotArg, c.seq, got, c.want)
		}
		if len(got) > 32 {
			t.Fatalf("cid %q len=%d > 32", got, len(got))
		}
		if strings.Count(got, gridIDSep) != c.seps {
			t.Fatalf("cid %q separator count %d, want %d", got, strings.Count(got, gridIDSep), c.seps)
		}
		if gotSeq := gridSeqFromClientID(got); gotSeq != c.seq {
			t.Fatalf("cid %q parsed seq=%d want %d", got, gotSeq, c.seq)
		}
	}
}

// gridNewClientID must keep the task id immediately after the obg prefix so
// gridClientIDOwner / gridClientIDInTask prefix matching still routes fills to
// the right task after the separator change.
func TestGridClientIDOwnerWithSeparators(t *testing.T) {
	a := testApp()
	a.grid.TaskID = "gALPHA"
	a.gridTaskOrder = []string{gridMainTaskID, "gALPHA", "gBETA"}
	cid := a.gridNewClientID("b3686", 7)
	if got := a.gridClientIDOwner(cid); got != "gALPHA" {
		t.Fatalf("owner of %q = %q, want gALPHA", cid, got)
	}
	if !a.gridClientIDInTask(cid, "gALPHA") {
		t.Fatalf("cid %q not scoped to gALPHA", cid)
	}
	if a.gridClientIDInTask(cid, "gBETA") {
		t.Fatalf("cid %q wrongly scoped to gBETA", cid)
	}
}

// Numeric task ids are short ("1", "2", ...). The owner lookup must still
// attribute them (bestLen must not start at len("main")), and the X separator
// must stop "1" from prefix-matching a different task "10".
func TestGridClientIDOwnerNumericTaskIDs(t *testing.T) {
	a := testApp()
	a.gridTaskOrder = []string{gridMainTaskID, "1", "10", "2"}
	cases := []struct {
		taskID string
		want   string
	}{
		{"1", "1"},
		{"2", "2"},
		{"10", "10"},
	}
	for _, c := range cases {
		a.grid.TaskID = c.taskID
		cid := a.gridNewClientID("b3686", 7)
		if got := a.gridClientIDOwner(cid); got != c.want {
			t.Fatalf("owner of %q = %q, want %q", cid, got, c.want)
		}
		for _, other := range []string{"1", "2", "10"} {
			wantIn := other == c.want
			if got := a.gridClientIDInTask(cid, other); got != wantIn {
				t.Fatalf("cid %q in task %q = %v, want %v", cid, other, got, wantIn)
			}
		}
	}
}

// New task ids are short, monotonic integers that are never reused after a
// delete, so an old task's journal rows cannot be folded into a new task.
func TestGridNewTaskIDIsNumericAndMonotonic(t *testing.T) {
	a := testApp()
	for want := 1; want <= 5; want++ {
		got := a.gridNewTaskID()
		if got != strconv.Itoa(want) {
			t.Fatalf("task id #%d = %q, want %q", want, got, strconv.Itoa(want))
		}
		if len(got) > 2 {
			t.Fatalf("task id %q too long for the 32-char budget", got)
		}
	}
	// Simulate deleting the newest task: the counter still advances.
	first := a.gridNewTaskID()
	if first != "6" {
		t.Fatalf("task id after delete = %q, want 6 (no reuse)", first)
	}
}
