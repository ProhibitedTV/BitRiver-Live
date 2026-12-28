package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const inspectSettings = `{"apiOrigin":"https://stream.example.org","servers":["https://pay.example.org"]}`

func TestBTCPayInspectFreshAndPaused(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "btcpay-connect.json")
	got, err := InspectBTCPayFiles(root)
	if err != nil || got != (BTCPayFiles{}) {
		t.Fatalf("empty folder: %+v %v", got, err)
	}
	if err := os.WriteFile(config, []byte(inspectSettings), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = InspectBTCPayFiles(root)
	if err != nil || got != (BTCPayFiles{CreatorSetup: true, VaultPending: true}) {
		t.Fatalf("before first start: %+v %v", got, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatal("inspection created state")
	}
	if _, err := openVault(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	got, err = InspectBTCPayFiles(root)
	if err != nil || got != (BTCPayFiles{VaultRetained: true}) {
		t.Fatalf("paused: %+v %v", got, err)
	}
}

func TestBTCPayInspectRestoreAndPriority(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "btcpay-connect.json"), []byte(inspectSettings), 0600); err != nil {
		t.Fatal(err)
	}
	vault, err := openVault(root)
	if err != nil {
		t.Fatal(err)
	}
	binding := storeBinding{ChannelID: "one", OwnerID: "owner", ServerURL: "https://pay.example.org", StoreID: "store", APIKey: storeTestKey}
	operator, err := json.Marshal([]storeBinding{binding})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "btcpay-stores.json"), operator, 0600); err != nil {
		t.Fatal(err)
	}
	if err := vault.save(binding); err != nil {
		t.Fatal(err)
	}
	binding.ChannelID = "two"
	if err := vault.save(binding); err != nil {
		t.Fatal(err)
	}
	binding.ChannelID = "three"
	binding.ServerURL = "https://retired.example.org"
	if err := vault.save(binding); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(root, "btcpay-links.key")
	before, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	got, err := InspectBTCPayFiles(root)
	want := BTCPayFiles{CreatorSetup: true, OperatorBindings: 1, CreatorBindings: 1, InactiveBindings: 2}
	if err != nil || got != want {
		t.Fatalf("bindings: %+v %v", got, err)
	}
	after, err := os.ReadFile(key)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("key changed")
	}
	if err := os.WriteFile(key, make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectBTCPayFiles(root); !errors.Is(err, ErrBTCPayVault) {
		t.Fatal("unmatched backup accepted")
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectBTCPayFiles(root); !errors.Is(err, ErrBTCPayVault) {
		t.Fatal("missing backup key accepted")
	}
	if _, err := os.Stat(key); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("key replaced")
	}
}

func TestBTCPayInspectPrivateErrors(t *testing.T) {
	for _, tt := range []struct {
		name, data string
		want       error
	}{
		{"btcpay-connect.json", `{"apiOrigin":"not-https","servers":["https://pay.example.org"]}`, ErrBTCPayOrigins},
		{"btcpay-connect.json", inspectSettings + storeTestKey, ErrBTCPayOrigins},
		{"btcpay-stores.json", `[{"apiKey":"` + storeTestKey + `"}]`, ErrBTCPayOperators},
	} {
		root := t.TempDir()
		file := filepath.Join(root, tt.name)
		if err := os.WriteFile(file, []byte(tt.data), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := InspectBTCPayFiles(root)
		if !errors.Is(err, tt.want) || strings.Contains(fmt.Sprint(got, err), storeTestKey) {
			t.Fatal("unexpected or unredacted error")
		}
	}
	if runtime.GOOS != "windows" {
		root := t.TempDir()
		file := filepath.Join(root, "btcpay-connect.json")
		if err := os.WriteFile(file, []byte(inspectSettings), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(file, 0666); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectBTCPayFiles(root); !errors.Is(err, ErrBTCPayOrigins) {
			t.Fatal("accepted writable settings")
		}
	}
}
