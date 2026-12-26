package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// licenses/, which ships with the app, has every module built into the
// Windows and the macOS build, at the version go.mod takes. After changing
// go.mod, run go run tools/licenses.go from the repository's root.
func TestLicensesHaveEveryModule(t *testing.T) {
	list, err := os.ReadFile("../licenses/README.txt")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, line := range strings.Split(string(list), "\n") {
		if f := strings.Fields(line); len(f) >= 2 {
			listed[f[0]+" "+f[1]] = true
		}
	}
	for _, target := range []string{"darwin/arm64", "darwin/amd64", "windows/amd64"} {
		goos, goarch, _ := strings.Cut(target, "/")
		cmd := exec.Command("go", "list", "-tags", "mygo_noinspector", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}", ".")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list for %s: %v", target, err)
		}
		for _, m := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if m == "" || listed[m] {
				continue
			}
			path, _, _ := strings.Cut(m, " ")
			if files, _ := os.ReadDir(filepath.Join("..", "licenses", filepath.FromSlash(path))); len(files) == 0 {
				t.Errorf("%s (%s) has no license in licenses/: go run tools/licenses.go", m, target)
			} else {
				t.Errorf("%s (%s) is not in licenses/README.txt at that version: go run tools/licenses.go", m, target)
			}
			listed[m] = true // once
		}
	}
	for _, f := range []string{"go/LICENSE", "../LICENSE"} {
		if _, err := os.Stat(filepath.Join("..", "licenses", f)); err != nil {
			t.Error(err)
		}
	}
}

// Code ported by hand keeps its project's license: a file that says
// "Ported from URL" has URL in a tools/ported/*/SOURCE, whose license
// licenses/ ships and README.txt lists. After adding one, run go run
// tools/licenses.go from the repository's root.
func TestPortedCodeIsLicensed(t *testing.T) {
	sources := map[string]string{} // URL → the folder of tools/ported
	dirs, _ := filepath.Glob(filepath.Join("..", "tools", "ported", "*", "SOURCE"))
	for _, f := range dirs {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		url, _, _ := strings.Cut(strings.TrimSpace(string(data)), " ")
		sources[url] = filepath.Base(filepath.Dir(f))
	}
	list, err := os.ReadFile("../licenses/README.txt")
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".pine") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(data), "\n") {
			rest, ok := strings.CutPrefix(strings.TrimSpace(line), "// Ported from ")
			if !ok {
				continue
			}
			url := strings.TrimRight(strings.Fields(rest)[0], ".,;:")
			name, ok := sources[url]
			switch {
			case !ok:
				t.Errorf("%s is ported from %s, which has no tools/ported/*/SOURCE", path, url)
			case !strings.Contains(string(list), "ported/"+name+"/"):
				t.Errorf("%s: licenses/README.txt does not list ported/%s: go run tools/licenses.go", path, name)
			default:
				if files, _ := os.ReadDir(filepath.Join("..", "licenses", "ported", name)); len(files) == 0 {
					t.Errorf("%s: licenses/ported/%s has no license: go run tools/licenses.go", path, name)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
