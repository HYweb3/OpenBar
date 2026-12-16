package main

import (
	"strings"
	"testing"
)

// The grid client id embeds the rung price in the slot (e.g. "b3686"). Before
// the fixed-width seq encoding, gridSeqFromClientID scanned every trailing
// digit, so seq=7 on slot b3686 read back as 36867. Each restart inflated seq
// ~5000x until the id passed 32 chars and validateOrder rejected every grid
// order with "Client ID must be 1 to 32 alphanumeric characters". These tests
// pin the round-trip so a restart can never inflate the counter again.

func TestGridSeqFixedWidthRoundTrip(t *testing.T) {
	task := "gdnlbzvfgr5fs"
	slots := []string{"a", "t", "h", "base", "b3681", "b3686", "s3697", "s3700", "b3", "s123456"}
	seqs := []int{0, 1, 7, 42, 999, 1000, 123456}
	for _, slot := range slots {
		for _, seq := range seqs {
			cid := gridClientID(task+slot, seq)
			if len(cid) > 32 {
				t.Fatalf("cid %q len=%d > 32", cid, len(cid))
			}
			if !strings.ContainsAny(cid, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") ||
				strings.IndexFunc(cid, func(r rune) bool {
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
		cid := gridClientID(task+slot, seq)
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

// Legacy variable-width ids from before the fix are still readable, but an
// already-inflated id (the 16-digit seq seen in the production journal) is
// capped to zero instead of seeding another oversized sequence.
func TestGridSeqLegacyInflatedIDIsCapped(t *testing.T) {
	if got := gridSeqFromClientID("obgb17"); got != 17 {
		t.Fatalf("legacy short id seq=%d, want 17", got)
	}
	inflated := "obggdnlbzvfgr5fsb36863703372037266985"
	if got := gridSeqFromClientID(inflated); got > gridSeqMax {
		t.Fatalf("inflated id seeded seq=%d above cap", got)
	}
	// A new id generated from the recovered seq always fits the venue limit.
	cid := gridClientID("gdnlbzvfgr5fsb3686", gridSeqFromClientID(inflated)+1)
	if len(cid) > 32 {
		t.Fatalf("recovered cid %q len=%d > 32", cid, len(cid))
	}
}
