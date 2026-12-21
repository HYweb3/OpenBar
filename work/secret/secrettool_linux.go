package secret

import (
	"fmt"
	"os/exec"
)

func system(string) Store {
	tool, err := exec.LookPath("secret-tool")
	if err != nil {
		return nil
	}
	s := secretTool{path: tool}
	// A lookup that finds nothing exits 1 quietly; one with no Secret
	// Service to ask (a headless box) says why on stderr.
	if _, code, err := run(tool, "", "lookup", "service", service, "key", "probe"); code != 0 && (code != 1 || err.Error() != "") {
		return nil
	}
	return memoize(s)
}

// secretTool is the Secret Service (GNOME Keyring, KWallet) through
// secret-tool(1), which reads the secret to store from stdin.
type secretTool struct{ path string }

func (s secretTool) Get(key string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	out, code, err := run(s.path, "", "lookup", "service", service, "key", key)
	if code == 1 && out == "" {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("secret-tool: %w", err)
	}
	return decode(out)
}

func (s secretTool) Set(key, value string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if _, _, err := run(s.path, encode(value), "store", "--label="+service+" "+key, "service", service, "key", key); err != nil {
		return fmt.Errorf("secret-tool: %w", err)
	}
	return nil
}

func (s secretTool) Delete(key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	// clear exits 1 when nothing matched: deleted already.
	if _, code, err := run(s.path, "", "clear", "service", service, "key", key); err != nil && code != 1 {
		return fmt.Errorf("secret-tool: %w", err)
	}
	return nil
}

func (secretTool) BackendName() string { return "secret-service" }
func (secretTool) IsOSProtected() bool { return true }
