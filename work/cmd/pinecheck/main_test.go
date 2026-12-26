package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestExtractPineBlocks(t *testing.T) {
	md := "Issue body\n```pine\n//@version=5\nindicator(\"T\")\nplot(close)\n```\ntext\n```go\npackage x\n```\n```\n//@version=6\nindicator(\"U\")\nplot(ta.sma(close, 14))\n```\n"
	got := extractPineBlocks(md)
	if len(got) != 2 {
		t.Fatalf("got %d blocks, want 2: %q", len(got), got)
	}
	if !strings.Contains(got[0], `indicator("T")`) || !strings.Contains(got[1], `indicator("U")`) {
		t.Fatalf("unexpected blocks: %q", got)
	}
}

func TestCheckSnippetLiveUpdates(t *testing.T) {
	bars := syntheticBars(100)
	before := slices.Clone(bars)
	r := checkSnippet(`//@version=5
indicator("Live")
plot(close)
if barstate.islast
    log.info(str.tostring(close, "#.00"))
`, bars, 5, nil)
	if r.compileErr != nil || r.runErr != nil || len(r.updateDurs) != 5 {
		t.Fatalf("live updates failed: %+v", r)
	}
	want := fmt.Sprintf("%.2f", before[len(before)-1].C+0.05)
	if len(r.logs) != 1 || r.logs[0].Msg != want {
		t.Fatalf("live output = %v, want close %s", r.logs, want)
	}
	if !slices.Equal(bars, before) {
		t.Fatal("live simulation changed the caller's bars")
	}
	if !strings.Contains(r.format(), "Live updates: 5") {
		t.Fatal("live timings missing from report")
	}
}

func TestCheckSnippetLiveRuntimeError(t *testing.T) {
	bars := syntheticBars(10)
	src := fmt.Sprintf(`//@version=5
indicator("Live failure")
if barstate.islast and close > %.10f
    runtime.error("live update failed")
plot(close)
`, bars[len(bars)-1].C+0.005)
	r := checkSnippet(src, bars, 5, nil)
	if r.compileErr != nil || r.runErr == nil || len(r.updateDurs) != 1 {
		t.Fatalf("expected failure on first live update: %+v", r)
	}
	if !strings.Contains(r.format(), "live update failed") {
		t.Fatal("live runtime error missing from report")
	}
}

func TestCheckSnippetOKAndError(t *testing.T) {
	bars := syntheticBars(100)
	okRes := checkSnippet("//@version=5\nindicator(\"SMA\", overlay=true)\nplot(ta.sma(close, 14))\n", bars, 0, nil)
	if okRes.compileErr != nil || okRes.runErr != nil || okRes.plots != 1 {
		t.Fatalf("expected OK with 1 plot, got: %+v", okRes)
	}
	badRes := checkSnippet("//@version=5\nindicator(\"Bad\")\nplot(nonexistent_fn(close))\n", bars, 0, nil)
	if badRes.compileErr == nil {
		t.Fatalf("expected compile error, got: %+v", badRes)
	}
}
