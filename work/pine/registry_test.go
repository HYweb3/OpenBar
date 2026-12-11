package pine

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
)

func TestLazyScriptDeclarationsAndConcurrentRun(t *testing.T) {
	files, err := filepath.Glob("../indicators/*.pine")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		eager, err := Compile(string(src))
		if err != nil {
			t.Fatal(err)
		}
		lazy, err := CompileLazy(string(src))
		if err != nil {
			t.Fatal(err)
		}
		a, b := reflect.ValueOf(eager).Elem(), reflect.ValueOf(lazy).Elem()
		for i := 0; i < a.NumField(); i++ {
			f := a.Type().Field(i)
			if f.IsExported() && !equalPineValue(a.Field(i), b.Field(i)) {
				t.Fatalf("%s: lazy metadata differs in %s", file, f.Name)
			}
		}
		bars := testBars(100)
		env := Env{Period: "60", IntervalMs: 3600000}
		want := eager.Run(nil, bars, nil, 0, env)
		var wg sync.WaitGroup
		var machines [2]*Machine
		for i := range machines {
			wg.Go(func() { machines[i] = lazy.Run(nil, bars, nil, 0, env) })
		}
		wg.Wait()
		for _, m := range machines {
			compareMachines(t, m, want)
		}
	}
}

func BenchmarkPineRegistry(b *testing.B) {
	files, err := filepath.Glob("../indicators/*.pine")
	if err != nil || len(files) == 0 {
		b.Fatalf("script files: %v", err)
	}
	for name, compile := range map[string]func(string) (*Script, error){"eager": Compile, "lazy": CompileLazy} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				var start, end runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&start)
				scripts := make([]*Script, len(files))
				for i, f := range files {
					src, err := os.ReadFile(f)
					if err != nil {
						b.Fatal(err)
					}
					scripts[i], err = compile(string(src))
					if err != nil {
						b.Fatal(err)
					}
				}
				runtime.GC()
				runtime.ReadMemStats(&end)
				b.ReportMetric(float64(int64(end.HeapAlloc)-int64(start.HeapAlloc)), "resident-B")
				runtime.KeepAlive(scripts)
			}
		})
	}
}
