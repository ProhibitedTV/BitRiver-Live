package service

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Only the API process should be able to read the key. Keep it separate
// from the directory containing encrypted bindings and its backups.
type storeVault struct {
	dir  string
	seal cipher.AEAD
}

var errVault = errors.New("BTCPay connection storage unavailable")

// OpenBTCPayFile accepts only regular files. On POSIX, keep secrets
// owner-only and prevent modification of the public server allowlist by
// group or other accounts. Native Windows installations use host ACLs.
func OpenBTCPayFile(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errVault
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	mask := os.FileMode(0077)
	if filepath.Base(path) == "btcpay-connect.json" {
		mask = 0022
	}
	if err != nil || !os.SameFile(before, after) || !after.Mode().IsRegular() || (runtime.GOOS != "windows" && after.Mode().Perm()&mask != 0) {
		file.Close()
		return nil, errVault
	}
	return file, nil
}

func privateVaultDirectory(info os.FileInfo) bool {
	return info.IsDir() && (runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0)
}

func openVault(root string) (*storeVault, error) {
	dir := filepath.Join(root, "btcpay-links")
	if os.MkdirAll(dir, 0700) != nil {
		return nil, errVault
	}
	info, err := os.Lstat(dir)
	if err != nil || !privateVaultDirectory(info) {
		return nil, errVault
	}
	path := filepath.Join(root, "btcpay-links.key")
	var data []byte
	key, err := OpenBTCPayFile(path)
	if errors.Is(err, os.ErrNotExist) {
		files, e := os.ReadDir(dir)
		if e != nil || len(files) != 0 {
			return nil, errVault
		}
		data = make([]byte, 32)
		rand.Read(data)
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return nil, errVault
		}
		if writePrivate(f, data) != nil {
			return nil, errVault
		}
	} else {
		if err != nil {
			return nil, errVault
		}
		return readExistingVault(dir, key)
	}
	return vaultWithKey(dir, data)
}

// readExistingVault consumes an already opened key without creating any files.
func readExistingVault(dir string, key *os.File) (*storeVault, error) {
	defer key.Close()
	data, err := io.ReadAll(io.LimitReader(key, 33))
	if err != nil || len(data) != 32 {
		return nil, errVault
	}
	return vaultWithKey(dir, data)
}

func vaultWithKey(dir string, data []byte) (*storeVault, error) {
	block, err := aes.NewCipher(data)
	if err != nil {
		return nil, errVault
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, errVault
	}
	return &storeVault{dir: dir, seal: seal}, nil
}

func writePrivate(f *os.File, data []byte) error {
	_, err := f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errVault
	}
	return nil
}

func bindingName(channelID string) string {
	return fmt.Sprintf("%x.link", sha256.Sum256([]byte(channelID)))
}

func (v *storeVault) save(cfg storeBinding) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return errVault
	}
	name := bindingName(cfg.ChannelID)
	ciphertext := v.seal.Seal(nil, nil, data, []byte(name))
	file, err := os.CreateTemp(v.dir, "pending-*")
	if err != nil {
		return errVault
	}
	defer os.Remove(file.Name())
	if writePrivate(file, ciphertext) != nil || os.Rename(file.Name(), filepath.Join(v.dir, name)) != nil {
		return errVault
	}
	return nil
}
func (v *storeVault) remove(id string) error {
	if err := os.Remove(filepath.Join(v.dir, bindingName(id))); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errVault
	}
	return nil
}
func (v *storeVault) load(accept func(storeBinding) error) error {
	entries, err := os.ReadDir(v.dir)
	if err != nil {
		return errVault
	}
	for _, item := range entries {
		name := item.Name()
		if !strings.HasSuffix(name, ".link") {
			continue
		}
		if !item.Type().IsRegular() {
			return errVault
		}
		file, err := OpenBTCPayFile(filepath.Join(v.dir, name))
		if err != nil {
			return errVault
		}
		encrypted, err := io.ReadAll(io.LimitReader(file, 16385))
		file.Close()
		if err != nil || len(encrypted) > 16384 {
			return errVault
		}
		data, err := v.seal.Open(nil, nil, encrypted, []byte(name))
		var cfg storeBinding
		if err != nil || json.Unmarshal(data, &cfg) != nil || name != bindingName(cfg.ChannelID) || accept(cfg) != nil {
			return errVault
		}
	}
	return nil
}
