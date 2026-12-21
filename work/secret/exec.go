//go:build darwin || linux

package secret

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// run runs name with args, writing stdin to it: the secrets travel there,
// never in args, which any user's ps can read.
func run(name string, stdin string, args ...string) (stdout string, code int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out.String(), exit.ExitCode(), errors.New(strings.TrimSpace(errOut.String()))
	}
	return out.String(), 0, err
}

// The OS tools keep the value base64'd: ASCII without spaces or quotes,
// whatever the user typed.
func encode(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }

func decode(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	return string(b), err
}
