package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadBTCPayConnect(t *testing.T) {
	dir := t.TempDir()
	cfg := `{"apiOrigin":"https://live.example.org","servers":["https://example.org"]}`
	if err := os.WriteFile(filepath.Join(dir, "btcpay-connect.json"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if p, err := loadDonationStores(filepath.Join(dir, "btcpay-stores.json")); err != nil || p == nil {
		t.Fatal(err)
	}
}

func TestLoadDonationStores(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stores.json")
	if p, err := loadDonationStores(path); err != nil || p != nil {
		t.Fatal("missing file must disable donations")
	}
	cfg := `[{"channelId":"test","ownerId":"owner","apiKey":"fixture-no-secret","storeId":"store","serverUrl":"https://store.example"}]`
	if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if p, err := loadDonationStores(path); err != nil || p == nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(cfg+"trailing"), 0600); err != nil {
		t.Fatal(err)
	}
	if p, err := loadDonationStores(path); p != nil || err == nil || strings.Contains(err.Error(), "fixture") {
		t.Fatal("malformed configuration must fail privately")
	}
}
