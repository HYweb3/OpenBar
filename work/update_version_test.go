package main

import "testing"

// The 关于 page and MCP serverInfo must report the exact git describe string
// injected by build-local.sh, not the stale packaged version.
func TestAppVersionUsesInjectedGitDescribe(t *testing.T) {
	old := buildVersionFull
	defer func() { buildVersionFull = old }()

	want := "v0.18.0-173-g843b49a"
	buildVersionFull = want
	if got := appVersion(); got != want {
		t.Fatalf("appVersion() = %q, want injected %q", got, want)
	}

	// Without injection, the packaged/dev fallback still returns something.
	buildVersionFull = ""
	if got := appVersion(); got == "" {
		t.Fatal("appVersion() is empty without build injection")
	}
}
