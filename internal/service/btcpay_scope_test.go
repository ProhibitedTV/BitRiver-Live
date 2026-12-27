package service

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const invoicePermissions = `{"permissions":["btcpay.store.cancreateinvoice:ourStore","btcpay.store.canviewinvoices:ourStore"]}`

func TestBTCPayScopeRefresh(t *testing.T) {
	var checks, reads atomic.Int32
	var grant atomic.Value
	grant.Store(invoicePermissions)
	var refused atomic.Bool
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token "+storeTestKey {
			t.Error("missing credential")
		}
		switch r.URL.Path {
		case "/api/v1/api-keys/current":
			checks.Add(1)
			if grant.Load().(string) == "" {
				w.WriteHeader(503)
				return
			}
			fmt.Fprint(w, grant.Load().(string))
		case invoiceBase:
			reads.Add(1)
			if refused.Load() {
				w.WriteHeader(403)
				return
			}
			fmt.Fprint(w, "[]")
		default:
			t.Error("unexpected route")
		}
	}))
	defer fixture.Close()
	cfg := fmt.Sprintf(`[{"channelId":"chan1","ownerId":"owner1","storeId":"ourStore","serverUrl":%q,"apiKey":%q}]`, fixture.URL, storeTestKey)
	p, err := NewBTCPay(strings.NewReader(cfg), fixture.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	s := p.store(donationChannel)
	expire := func() { s.mu.Lock(); s.scopeUntil = time.Time{}; s.mu.Unlock() }
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if _, err := p.Recent(t.Context(), donationChannel); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if checks.Load() != 1 || reads.Load() != 8 {
		t.Errorf("checks %d, reads %d", checks.Load(), reads.Load())
	}
	for _, bad := range []string{"", strings.ReplaceAll(invoicePermissions, "ourStore", "different"), `{"permissions":["unrestricted"]}`} {
		grant.Store(bad)
		expire()
		before := checks.Load()
		if _, err := p.Recent(t.Context(), donationChannel); !errors.Is(err, ErrDonationUnavailable) {
			t.Fatal("history used stale permission")
		}
		if _, err := p.Issue(t.Context(), donationChannel, "lightning", 1000); !errors.Is(err, ErrDonationUnavailable) {
			t.Fatal("checkout used stale permission")
		}
		if checks.Load() != before+1 || reads.Load() != 8 {
			t.Fatal("unavailable scope did not pause requests")
		}
	}
	expire()
	grant.Store(invoicePermissions)
	refused.Store(true)
	for range 2 {
		if _, err := p.Recent(t.Context(), donationChannel); err != ErrDonationUnavailable {
			t.Fatal(err)
		}
	}
	if reads.Load() != 9 {
		t.Fatal("provider rejection did not invalidate scope")
	}
	refused.Store(false)
	expire()
	if _, err := p.Recent(t.Context(), donationChannel); err != nil {
		t.Fatal("did not recover", err)
	}
}

func TestBTCPayApprovalLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const server = "https://pay.example.org"
		p := &CreatorStores{BTCPay: &BTCPay{}, origins: []string{server}, pending: map[string]*grant{}}
		if _, err := p.Begin(donationChannel, "owner", server); err != nil {
			t.Fatal(err)
		}
		p.mu.Lock()
		first := p.pending[donationChannel.ID]
		first.candidate = &donationStore{}
		p.mu.Unlock()
		time.Sleep(5 * time.Minute)
		if _, err := p.Begin(donationChannel, "owner", server); err != nil {
			t.Fatal(err)
		}
		p.mu.Lock()
		if first.candidate != nil {
			t.Fatal("superseded candidate retained")
		}
		next := p.pending[donationChannel.ID]
		next.candidate = &donationStore{}
		p.mu.Unlock()
		time.Sleep(6 * time.Minute)
		synctest.Wait()
		p.mu.Lock()
		if p.pending[donationChannel.ID] != next {
			t.Fatal("replacement expired early")
		}
		p.mu.Unlock()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		p.mu.Lock()
		defer p.mu.Unlock()
		if len(p.pending) != 0 || next.candidate != nil {
			t.Fatal("idle credential retained")
		}
	})
}

func TestBTCPayPrivateFiles(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenBTCPayFile(dir); err == nil {
		t.Fatal("directory accepted as settings")
	}
	if runtime.GOOS == "windows" {
		t.Skip("native Windows ACLs are host-managed")
	}
	vault, err := openVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "btcpay-links.key")
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := openVault(dir); err == nil {
		t.Fatal("accepted shared credential")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(vault.dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := openVault(dir); err == nil {
		t.Fatal("accepted shared directory")
	}
	link := filepath.Join(dir, "btcpay-stores.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenBTCPayFile(link); err == nil {
		t.Fatal("accepted symlink")
	}
}
