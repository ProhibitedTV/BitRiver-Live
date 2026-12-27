package main

import (
	"errors"
	"os"
	"path/filepath"

	"bitriver-live/internal/service"
)

// The existing API data mount is private to the operator. An absent file
// leaves the feature off. Never include file contents in diagnostics.
func loadDonationStores(path string) (service.DonationInvoices, error) {
	var base *service.BTCPay
	var provider service.DonationInvoices
	file, err := service.OpenBTCPayFile(path)
	if err == nil {
		defer file.Close()
		base, err = service.NewBTCPay(file, nil)
		if err != nil {
			return nil, err
		}
		provider = base
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("check BTCPay store configuration file and private permissions")
	}
	root := filepath.Dir(path)
	connect, err := service.OpenBTCPayFile(filepath.Join(root, "btcpay-connect.json"))
	if errors.Is(err, os.ErrNotExist) {
		return provider, nil
	}
	if err != nil {
		return provider, errors.New("check BTCPay connection settings file and permissions")
	}
	defer connect.Close()
	configured, err := service.NewCreatorStores(base, root, connect, nil)
	if err != nil {
		return provider, err
	}
	return configured, nil
}
