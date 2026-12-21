package secret

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	crypt32       = syscall.NewLazyDLL("crypt32.dll")
	kernel32      = syscall.NewLazyDLL("kernel32.dll")
	procProtect   = crypt32.NewProc("CryptProtectData")
	procUnprotect = crypt32.NewProc("CryptUnprotectData")
	procLocalFree = kernel32.NewProc("LocalFree")
)

const cryptprotectUIForbidden = 0x1

func system(dir string) Store {
	if dir == "" || procProtect.Find() != nil || procUnprotect.Find() != nil {
		return nil
	}
	// DPAPI seals alike plaintexts differently: memo is what spares the
	// file a write on every settings save.
	return memoize(&dpapiVault{file: filepath.Join(dir, "credentials.json")})
}

// dpapiVault keeps each secret sealed by DPAPI for the current Windows
// user, as "dpapi:<base64>" in a JSON file beside the settings: only that
// user on this machine can open them.
type dpapiVault struct {
	mu   sync.Mutex
	file string
	m    map[string]string
}

type dataBlob struct {
	n    uint32
	data *byte
}

func blobOf(b []byte) *dataBlob {
	if len(b) == 0 {
		return &dataBlob{}
	}
	return &dataBlob{n: uint32(len(b)), data: &b[0]}
}

func (b *dataBlob) bytes() []byte {
	if b.data == nil {
		return nil
	}
	return append([]byte(nil), unsafe.Slice(b.data, b.n)...)
}

func dpapi(proc *syscall.LazyProc, in []byte) ([]byte, error) {
	var out dataBlob
	r, _, err := proc.Call(uintptr(unsafe.Pointer(blobOf(in))), 0, 0, 0, 0, cryptprotectUIForbidden, uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return nil, err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.data)))
	return out.bytes(), nil
}

func (v *dpapiVault) load() error {
	if v.m != nil {
		return nil
	}
	v.m = map[string]string{}
	data, err := os.ReadFile(v.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(data, &v.m)
	}
	if err != nil {
		v.m = nil
	}
	return err
}

func (v *dpapiVault) save() error {
	data, err := json.MarshalIndent(v.m, "", "  ")
	if err != nil {
		return err
	}
	tmp := v.file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, v.file)
}

func (v *dpapiVault) Get(key string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.load(); err != nil {
		return "", err
	}
	sealed, ok := strings.CutPrefix(v.m[key], "dpapi:")
	if !ok {
		return "", ErrNotFound
	}
	b, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	plain, err := dpapi(procUnprotect, b)
	return string(plain), err
}

func (v *dpapiVault) Set(key, value string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.load(); err != nil {
		return err
	}
	sealed, err := dpapi(procProtect, []byte(value))
	if err != nil {
		return err
	}
	v.m[key] = "dpapi:" + base64.StdEncoding.EncodeToString(sealed)
	return v.save()
}

func (v *dpapiVault) Delete(key string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.load(); err != nil {
		return err
	}
	if _, ok := v.m[key]; !ok {
		return nil
	}
	delete(v.m, key)
	return v.save()
}

func (*dpapiVault) BackendName() string { return "dpapi" }
func (*dpapiVault) IsOSProtected() bool { return true }
