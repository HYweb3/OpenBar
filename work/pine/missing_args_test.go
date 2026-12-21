package pine

import (
	"fmt"
	"strings"
	"testing"
)

// The script editor compiles on every key: a call typed with its arguments
// still to come, as math.abs(), is an error to show, never a panic.
func TestEveryBuiltinWithoutArgumentsCompiles(t *testing.T) {
	var panicked []string
	for _, name := range Names() {
		fn, ok := strings.CutSuffix(name, "(")
		if !ok {
			continue
		}
		for _, head := range []string{"indicator(\"x\")", "strategy(\"x\")"} {
			src := "//@version=6\n" + head + "\nx = " + fn + "()\nplot(0)\n"
			if msg := compileRecovering(src); msg != "" {
				panicked = append(panicked, fn+": "+msg)
				break
			}
		}
	}
	if len(panicked) > 0 {
		t.Errorf("%d builtins panic compiled without their arguments:\n%s", len(panicked), strings.Join(panicked, "\n"))
	}
}

func compileRecovering(src string) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	Compile(src)
	return ""
}
