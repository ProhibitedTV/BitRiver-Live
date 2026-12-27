package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCreatorStorePermissions(t *testing.T) {
	for _, permissions := range [][]string{
		nil, {createInvoicePermission, viewInvoicesPermission},
		{createInvoicePermission + ":one", viewInvoicesPermission + ":two"},
		{createInvoicePermission + ":one", viewInvoicesPermission + ":one", "unrestricted"},
		{createInvoicePermission + ":one", createInvoicePermission + ":one"},
		{createInvoicePermission + ":../", viewInvoicesPermission + ":../"},
	} {
		if storeScope(permissions) != "" {
			t.Error("accepted excessive, invalid or mismatched scope")
		}
	}
	for _, raw := range []string{"http://example.org", "https://host/path", "https://host/", "https://user@host", "https://host?x", "https://host#x", "https://host\\example.org"} {
		if httpsOrigin(raw) {
			t.Error("unsafe origin", raw)
		}
	}
}

func TestCreatorStoreLifecycle(t *testing.T) {
	var calls atomic.Int32
	var order atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "token "+storeTestKey {
			t.Error("missing API key")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/api-keys/current":
			fmt.Fprint(w, `{"permissions":["btcpay.store.canviewinvoices:ourStore","btcpay.store.cancreateinvoice:ourStore"]}`)
		case "POST " + invoiceBase:
			var in struct {
				Amount   string
				Metadata struct{ OrderID string }
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || in.Amount != "0.00001" || !strings.HasPrefix(in.Metadata.OrderID, "bitriver-check:") {
				t.Error("probe invoice not isolated")
			}
			order.Store(in.Metadata.OrderID)
			fmt.Fprintf(w, `{"id":"probe","storeId":"ourStore","currency":"BTC","amount":0.00001,"metadata":{"orderId":%q,"bitriverMethod":"lightning"},"status":"New","expirationTime":%d}`, in.Metadata.OrderID, time.Now().Unix()+300)
		case "GET " + invoiceBase + "/probe/payment-methods":
			// Synthetic Bech32 envelope with no redeemable payment.
			fmt.Fprint(w, `[{"activated":true,"due":"0.00001","paymentMethodId":"BTC-LN","destination":"lnbc10u1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqpup5vh"}]`)
		case "GET " + invoiceBase + "/probe":
			fmt.Fprintf(w, `{"id":"probe","storeId":"ourStore","currency":"BTC","amount":0.00001,"metadata":{"orderId":%q,"bitriverMethod":"lightning"},"status":"New"}`, order.Load())
		default:
			t.Errorf("wrong route %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	root := t.TempDir()
	cfg := fmt.Sprintf(`{"apiOrigin":"https://live.example.org","servers":[%q]}`, srv.URL)
	load := func() (*CreatorStores, error) {
		return NewCreatorStores(nil, root, strings.NewReader(cfg), srv.Client().Transport)
	}
	p, err := load()
	if err != nil {
		t.Fatal(err)
	}
	ch := donationChannel
	const session = "owner-session"
	if _, err := p.Begin(ch, session, srv.URL+".example"); !errors.Is(err, ErrConnectionInvalid) {
		t.Fatal("unlisted server")
	}
	begin := func() (StoreApproval, string) {
		grant, err := p.Begin(ch, session, srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		target, _ := url.Parse(grant.URL)
		callback, _ := url.Parse(target.Query().Get("redirect"))
		if callback.Host != "live.example.org" || callback.Path != BTCPayCallback || len(target.Query()["permissions"]) != 2 || target.Query().Get("selectiveStores") != "true" || strings.Contains(grant.URL, grant.Browser) {
			t.Fatal("unsafe authorization link")
		}
		return grant, callback.Query().Get("state")
	}
	a, state := begin()
	p.mu.Lock()
	p.pending[ch.ID].expires = time.Now().Add(-time.Second)
	p.mu.Unlock()
	if p.Approve(t.Context(), state, a.Browser, srv.URL, storeTestKey) == nil {
		t.Fatal("expired approval")
	}
	a, state = begin()
	for _, args := range [][3]string{{state, "different", srv.URL}, {state, "different", "null"}, {"x", a.Browser, srv.URL}, {state, a.Browser, "https://other.example"}} {
		if p.Approve(t.Context(), args[0], args[1], args[2], storeTestKey) == nil {
			t.Fatal("invalid callback")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected network request")
	}
	var wg sync.WaitGroup
	var winners atomic.Int32
	for range 4 {
		wg.Go(func() {
			if p.Approve(t.Context(), state, a.Browser, srv.URL, storeTestKey) == nil {
				winners.Add(1)
			}
		})
	}
	wg.Wait()
	info := p.Info(ch, session)
	if winners.Load() != 1 || calls.Load() != 4 || info.Phase != "ready" || info.StoreID != "ourStore" || len(p.Methods(ch)) != 0 {
		t.Fatalf("probe failed: %v calls %d", info.Phase, calls.Load())
	}
	if p.Info(ch, "other").StoreID != "" || p.Update(ch, "other", "activate", info.Reference) == nil || p.Update(ch, session, "activate", "stale") == nil {
		t.Fatal("wrong session or reference accepted")
	}
	original := p.vault.dir
	p.vault.dir = filepath.Join(root, "missing")
	if p.Update(ch, session, "activate", info.Reference) == nil || p.store(ch) != nil {
		t.Fatal("published after persistence error")
	}
	p.vault.dir = original
	if err := p.Update(ch, session, "activate", info.Reference); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Begin(ch, session, srv.URL); err == nil {
		t.Fatal("overwrote existing recipient")
	}
	path := filepath.Join(original, bindingName(ch.ID))
	sealed, err := os.ReadFile(path)
	if err != nil || bytes.Contains(sealed, []byte(storeTestKey)) || bytes.Contains(sealed, []byte("ourStore")) {
		t.Fatal("plaintext binding")
	}
	p, err = load()
	if err != nil || p.store(ch) == nil || p.Info(ch, session).Phase != "connected" {
		t.Fatal("restore", err)
	}
	other := ch
	other.OwnerID = "someone"
	if p.store(other) != nil || p.Info(other, "other").StoreID != "" {
		t.Fatal("store crossed owners")
	}
	ref := p.Info(ch, session).Reference
	if p.Update(ch, session, "disconnect", "stale") == nil || p.Update(ch, session, "disconnect", ref) != nil {
		t.Fatal("disconnect")
	}
	if again, err := load(); err != nil || again.store(ch) != nil {
		t.Fatal("disconnected store restored")
	}
	sealed[len(sealed)-1] ^= 1
	if os.WriteFile(path, sealed, 0600) != nil {
		t.Fatal("fixture")
	}
	if _, err := load(); err == nil {
		t.Fatal("corrupt binding accepted")
	}
}

func TestCreatorStoreBadGrantAndOperatorPriority(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/api-keys/current" {
			t.Error("unexpected invoice")
		}
		fmt.Fprint(w, `{"permissions":["unrestricted"]}`)
	}))
	defer srv.Close()
	cfg := fmt.Sprintf(`{"apiOrigin":"https://app.example","servers":[%q]}`, srv.URL)
	ch := donationChannel
	p, err := NewCreatorStores(nil, t.TempDir(), strings.NewReader(cfg), srv.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := p.Begin(ch, "session", srv.URL)
	if p.Approve(t.Context(), p.pending[ch.ID].state, a.Browser, srv.URL, storeTestKey) != ErrStoreCheck || p.Info(ch, "session").Phase != "failed" {
		t.Fatal("bad grant")
	}
	if p.Update(ch, "session", "activate", p.Info(ch, "session").Reference) == nil {
		t.Fatal("activated unverified grant")
	}
	base := testStore(t, func(http.ResponseWriter, *http.Request) { t.Error("operator store contacted") })
	p, err = NewCreatorStores(base, t.TempDir(), strings.NewReader(cfg), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Begin(ch, "session", srv.URL); err == nil || p.Info(ch, "session").Phase != "managed" {
		t.Fatal("operator override")
	}
}
