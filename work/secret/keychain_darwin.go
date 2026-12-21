package secret

import (
	"fmt"
	"os"
)

const securityTool = "/usr/bin/security"

func system(string) Store {
	if _, err := os.Stat(securityTool); err != nil {
		return nil
	}
	return memoize(keychain{})
}

// keychain is the login Keychain, driven by security(1) in its interactive
// mode: the command, with the secret, goes in on stdin.
type keychain struct{}

// errItemNotFound is security's exit status for errSecItemNotFound.
const errItemNotFound = 44

func (keychain) do(command string) (string, error) {
	out, code, err := run(securityTool, command+"\n", "-i")
	if code == errItemNotFound {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("keychain: %w", err)
	}
	return out, nil
}

func (k keychain) Get(key string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	out, err := k.do(fmt.Sprintf("find-generic-password -s %s -a %s -w", service, key))
	if err != nil {
		return "", err
	}
	return decode(out)
}

func (k keychain) Set(key, value string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	_, err := k.do(fmt.Sprintf("add-generic-password -U -s %s -a %s -l %s -w %s", service, key, service, encode(value)))
	return err
}

func (k keychain) Delete(key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	_, err := k.do(fmt.Sprintf("delete-generic-password -s %s -a %s", service, key))
	return err
}

func (keychain) BackendName() string { return "keychain" }
func (keychain) IsOSProtected() bool { return true }
