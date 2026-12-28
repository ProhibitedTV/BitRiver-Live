package service

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
)

// BTCPayFiles describes local inputs only. Do not include paths, recipients,
// origins, key material or error text from the files in operator reports.
type BTCPayFiles struct {
	OperatorBindings int
	CreatorSetup     bool
	CreatorBindings  int
	InactiveBindings int
	VaultPending     bool
	VaultRetained    bool
}

var (
	ErrBTCPayDirectory = errors.New("cannot inspect the API data directory")
	ErrBTCPayOperators = errors.New("check btcpay-stores.json format and private permissions")
	ErrBTCPayOrigins   = errors.New("check btcpay-connect.json permissions and distinct HTTPS origins")
	ErrBTCPayVault     = errors.New("check link permissions and restore the matching link directory and key together")
)

// InspectBTCPayFiles is an offline check. Never call the startup constructor
// here: a first start creates a vault, whereas inspection must leave it absent.
func InspectBTCPayFiles(root string) (BTCPayFiles, error) {
	var result BTCPayFiles
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return result, ErrBTCPayDirectory
	}
	var operators *BTCPay
	file, err := OpenBTCPayFile(filepath.Join(root, "btcpay-stores.json"))
	if err == nil {
		operators, err = NewBTCPay(file, nil)
		file.Close()
		if err != nil {
			return result, ErrBTCPayOperators
		}
		result.OperatorBindings = len(operators.stores)
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, ErrBTCPayOperators
	}

	dir := filepath.Join(root, "btcpay-links")
	keyPath := filepath.Join(root, "btcpay-links.key")
	connect, err := OpenBTCPayFile(filepath.Join(root, "btcpay-connect.json"))
	if errors.Is(err, os.ErrNotExist) {
		// With creator setup paused, leave even encrypted credentials alone.
		for _, path := range []string{dir, keyPath} {
			if _, e := os.Lstat(path); e == nil {
				result.VaultRetained = true
			} else if !errors.Is(e, os.ErrNotExist) {
				return result, ErrBTCPayVault
			}
		}
		return result, nil
	}
	if err != nil {
		return result, ErrBTCPayOrigins
	}
	settings, err := parseCreatorSettings(connect)
	connect.Close()
	if err != nil {
		return result, ErrBTCPayOrigins
	}
	result.CreatorSetup = true

	info, err = os.Lstat(dir)
	missingDir := errors.Is(err, os.ErrNotExist)
	if !missingDir && (err != nil || !privateVaultDirectory(info)) {
		return result, ErrBTCPayVault
	}
	key, err := OpenBTCPayFile(keyPath)
	if errors.Is(err, os.ErrNotExist) {
		if !missingDir {
			entries, e := os.ReadDir(dir)
			if e != nil || len(entries) != 0 {
				return result, ErrBTCPayVault
			}
		}
		result.VaultPending = true
		return result, nil
	}
	if err != nil {
		return result, ErrBTCPayVault
	}
	vault, err := readExistingVault(dir, key)
	if err != nil || missingDir {
		return result, ErrBTCPayVault
	}
	err = vault.load(func(cfg storeBinding) error {
		if !slices.Contains(settings.Servers, cfg.ServerURL) || (operators != nil && operators.stores[cfg.ChannelID] != nil) {
			result.InactiveBindings++
			return nil
		}
		if !validCreatorBinding(cfg) {
			return errVault
		}
		result.CreatorBindings++
		return nil
	})
	if err != nil {
		return BTCPayFiles{}, ErrBTCPayVault
	}
	return result, nil
}
