package main

import (
	"errors"
	"runtime"

	"github.com/egoist/mygo"

	"candle/secret"
)

// onDevice is whether this is a phone or a tablet.
const onDevice = runtime.GOOS == "ios" || runtime.GOOS == "android"

// deviceSecrets is a phone's or tablet's own store: iOS's Keychain, or on
// Android files encrypted with a key of its Keystore. They stay on the device,
// as the credentials the settings page says are this machine's alone.
type deviceSecrets struct{}

func (deviceSecrets) Get(key string) (string, error) {
	v, err := mygo.Secrets.Get(key)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return "", secret.ErrNotFound
	}
	return string(v), err
}

func (deviceSecrets) Set(key, value string) error {
	return mygo.Secrets.Set(key, []byte(value), mygo.SecretOptions{ThisDeviceOnly: true})
}

func (deviceSecrets) Delete(key string) error { return mygo.Secrets.Delete(key) }
func (deviceSecrets) BackendName() string     { return "device" }
func (deviceSecrets) IsOSProtected() bool     { return true }
