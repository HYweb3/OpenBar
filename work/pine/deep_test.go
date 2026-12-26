package pine

import (
	"strings"
	"testing"
)

// A line nested deeper than the stack holds is an error, not the end of the
// app: a stack overflow cannot be recovered from.
func TestDeepLineIsAnError(t *testing.T) {
	for _, expr := range []string{strings.Repeat("-", 250_000) + "close", "1" + strings.Repeat("+1", 125_000)} {
		if _, err := Compile("//@version=6\nindicator(\"x\")\nplot(" + expr + ")\n"); err == nil {
			t.Error("compiled")
		}
	}
}
