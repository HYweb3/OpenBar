package main

import (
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

func TestCheckSnippetOKAndError(t *testing.T) {
	bars := syntheticBars(100)
	okRes := checkSnippet("//@version=5\nindicator(\"SMA\", overlay=true)\nplot(ta.sma(close, 14))\n", bars)
	if okRes.compileErr != nil || okRes.runErr != nil || okRes.plots != 1 {
		t.Fatalf("expected OK with 1 plot, got: %+v", okRes)
	}
	badRes := checkSnippet("//@version=5\nindicator(\"Bad\")\nplot(nonexistent_fn(close))\n", bars)
	if badRes.compileErr == nil {
		t.Fatalf("expected compile error, got: %+v", badRes)
	}
}
