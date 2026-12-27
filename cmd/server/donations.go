package main

import (
	"errors"
	"os"

	"bitriver-live/internal/service"
)

// The existing API data mount is private to the operator. An absent file
// leaves the feature off. Never include file contents in diagnostics.
func loadDonationStores(path string) (service.DonationInvoices, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("unable to open BTCPay store configuration")
	}
	defer file.Close()
	provider, err := service.NewBTCPay(file, nil)
	if err != nil {
		return nil, err
	}
	return provider, nil
}
