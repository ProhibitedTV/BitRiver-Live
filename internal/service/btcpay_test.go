package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bitriver-live/internal/domain"
)

// Expired 2500u example from lightning/bolts 11-payment-encoding.md.
const boltExample = "lnbc2500u1pvjluezsp5zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zygspp5qqqsyqcyq5rqwzqfqqqsyqcyq5rqwzqfqqqsyqcyq5rqwzqfqypqdq5xysxxatsyp3k7enxv4jsxqzpu9qrsgquk0rl77nj30yxdy8j9vdx85fkpmdla2087ne0xh8nhedh8w27kyke0lp53ut353s06fv3qfegext0eh0ymjpf39tuven09sam30g4vgpfna3rh"
const storeTestKey = "fake-fixture-value-only"

var donationChannel = domain.Channel{ID: "chan1", OwnerID: "owner1"}

func testStore(t *testing.T, serve http.HandlerFunc) *BTCPay {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/api-keys/current" {
			fmt.Fprint(w, invoicePermissions)
			return
		}
		serve(w, r)
	}))
	t.Cleanup(srv.Close)
	cfg := fmt.Sprintf(`[{"channelId":"chan1","ownerId":"owner1","serverUrl":%q,"apiKey":%q,"storeId":"ourStore","methods":["lightning","onchain"]}]`, srv.URL, storeTestKey)
	p, err := NewBTCPay(strings.NewReader(cfg), srv.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

const invoiceBase = "/api/v1/stores/ourStore/invoices"
const settledExample = `{"id":"i1","storeId":"ourStore","currency":"BTC","amount":"0.0025","paidAmount":"0.0025","metadata":{"orderId":"bitriver:chan1:owner1","bitriverMethod":"lightning"},"status":"Settled","additionalStatus":"None","paymentMethods":[{"paymentMethodId":"BTC-LN","payments":[{"id":"payment1","value":"0.0025","receivedDate":112,"status":"Settled"}]}]}`

func TestBTCPayInvoiceAndConfirmation(t *testing.T) {
	for _, tc := range []struct{ method, id, dest string }{
		{"lightning", "BTC-LN", boltExample},
		{"onchain", "BTC-CHAIN", "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4"},
	} {
		t.Run(tc.method, func(t *testing.T) {
			row := strings.NewReplacer("lightning", tc.method, "BTC-LN", tc.id).Replace(settledExample)
			provider := testStore(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "token "+storeTestKey {
					t.Error("missing store credentials")
				}
				switch r.Method + " " + r.URL.Path {
				case "POST " + invoiceBase:
					var in struct {
						Amount, Currency string
						Metadata         map[string]string
						Checkout         struct {
							PaymentMethods     []string
							LazyPaymentMethods bool
							PaymentTolerance   *int
						}
					}
					if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Amount != "0.0025" || in.Currency != "BTC" || in.Metadata["orderId"] != "bitriver:chan1:owner1" || in.Metadata["bitriverMethod"] != tc.method || strings.Join(in.Checkout.PaymentMethods, ",") != tc.id || in.Checkout.PaymentTolerance == nil || *in.Checkout.PaymentTolerance != 0 || in.Checkout.LazyPaymentMethods {
						t.Errorf("invalid invoice terms %+v", in)
					}
					fmt.Fprintf(w, `{"id":"i1","storeId":"ourStore","currency":"BTC","amount":0.0025,"metadata":{"orderId":"bitriver:chan1:owner1","bitriverMethod":%q},"status":"New","expirationTime":%d}`, tc.method, time.Now().Unix()+300)
				case "GET " + invoiceBase + "/i1/payment-methods":
					fmt.Fprintf(w, `[{"activated":true,"due":"0.00250000","paymentMethodId":%q,"destination":%q}]`, tc.id, tc.dest)
				case "GET " + invoiceBase + "/i1":
					if r.URL.Query().Get("includePaymentMethods") != "true" {
						t.Error("payment evidence required")
					}
					fmt.Fprint(w, row)
				case "GET " + invoiceBase:
					q := r.URL.Query()
					if q.Get("status") != "Settled" || q.Get("orderId") != "bitriver:chan1:owner1" || q.Get("includePaymentMethods") != "true" {
						t.Error("missing store filters")
					}
					fmt.Fprintf(w, "[%s,%s,%s,%s]", row, row, strings.NewReplacer("i1", "i2", "chan1", "other").Replace(row), strings.NewReplacer("i1", "i3", "None", "Marked").Replace(row))
				default:
					t.Errorf("unexpected route %s", r.URL)
				}
			})
			ctx := t.Context()
			v, err := provider.Issue(ctx, donationChannel, tc.method, 250000)
			if err != nil || v.Destination != tc.dest || v.Method != tc.method || v.Sats != 250000 || v.Receipt == "" || strings.Contains(v.Receipt, storeTestKey) {
				t.Fatalf("checkout failed: %v", err)
			}
			if _, err = provider.Status(ctx, donationChannel, v.Receipt+"x"); !errors.Is(err, ErrDonationInvalid) {
				t.Fatal("accepted forged receipt")
			}
			status, err := provider.Status(ctx, donationChannel, v.Receipt)
			if err != nil || status.Status != "confirmed" {
				t.Fatalf("status %v %v", status, err)
			}
			recent, err := provider.Recent(ctx, donationChannel)
			if err != nil || len(recent) != 1 || recent[0] != (DonationReceipt{ID: "i1", Method: tc.method, Sats: 250000, ReceivedAt: 112}) {
				t.Fatalf("receipts: %v %v", recent, err)
			}
		})
	}
}

func TestBTCPaySettlementEvidence(t *testing.T) {
	for _, tc := range []struct{ from, to, want string }{
		{"None", "Marked", "review"}, {"None", "PaidOver", "confirmed"}, {"None", "PaidPartial", "review"},
		{"BTC-LN", "BTC-CHAIN", "review"}, {`"value":"0.0025"`, `"value":"0.0024"`, "review"},
		{`"paidAmount":"0.0025"`, `"paidAmount":"0.0005"`, "review"},
		{"Settled", "Processing", "processing"}, {"Settled", "Expired", "expired"}, {"Settled", "Invalid", "expired"},
		{"ourStore", "other", ""}, {"owner1", "other", ""}, {"chan1", "other", ""}, {"BTC", "USD", ""},
	} {
		p := testStore(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, strings.Replace(settledExample, tc.from, tc.to, 1))
		})
		got, err := p.Status(t.Context(), donationChannel, p.store(donationChannel).receipt(receiptTerms{id: "i1", method: "lightning", sats: 250000, until: time.Now().Add(time.Minute).Unix()}))
		if got.Status != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%s -> %s got %+v err %v", tc.from, tc.to, got, err)
		}
	}
}

func TestBTCPayRestrictions(t *testing.T) {
	for _, url := range []string{"http://test.example", "https://user@host", "https://host/path", "https://host?foo=bar"} {
		_, err := NewBTCPay(strings.NewReader(fmt.Sprintf(`[{"serverUrl":%q,"ownerId":"o","channelId":"c","apiKey":%q,"storeId":"s"}]`, url, storeTestKey)), nil)
		if err == nil || strings.Contains(err.Error(), storeTestKey) {
			t.Error("bad URL or unsafe error")
		}
	}
	p := testStore(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != invoiceBase {
			t.Error("followed redirect")
		}
		http.Redirect(w, r, "/elsewhere?key="+storeTestKey, 307)
	})
	ctx := t.Context()
	other := domain.Channel{ID: "chan1", OwnerID: "new"}
	if len(p.Methods(other)) > 0 || len(p.Methods(donationChannel)) != 2 {
		t.Fatal("wrong owner binding")
	}
	if _, err := p.Recent(ctx, other); !errors.Is(err, ErrDonationDisabled) {
		t.Fatal(err)
	}
	if _, err := p.Issue(ctx, donationChannel, "lightning", 0); !errors.Is(err, ErrDonationInvalid) {
		t.Fatal(err)
	}
	if _, err := p.Issue(ctx, donationChannel, "lightning", 1); err != ErrDonationUnavailable {
		t.Fatal(err)
	}
	if _, err := p.Issue(ctx, donationChannel, "card", 1); err != ErrDonationInvalid {
		t.Fatal(err)
	}
	if _, err := p.Status(ctx, donationChannel, "../.bad"); err != ErrDonationInvalid {
		t.Fatal(err)
	}
}

func TestLightningEnvelope(t *testing.T) {
	if !domain.ValidLightningRequest(strings.ToUpper(boltExample), 250000) || domain.ValidLightningRequest(boltExample, 250001) {
		t.Error("amount or case")
	}
	for _, bad := range []string{boltExample + "x", "lightning:" + boltExample, strings.Replace(boltExample, "lnbc", "lntb", 1), "L" + boltExample[1:], boltExample + "?amount=1", strings.Replace(boltExample, "2500u", "2501u", 1)} {
		if domain.ValidLightningRequest(bad, 250000) {
			t.Error("accepted malformed invoice")
		}
	}
}

func TestBTCPayReceiptTermsAndLifetime(t *testing.T) {
	var requests atomic.Int32
	p := testStore(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, settledExample)
	})
	store := p.store(donationChannel)
	token := func(method string, sats int64, expires int64) string {
		return store.receipt(receiptTerms{id: "i1", method: method, sats: sats, until: expires})
	}
	now := time.Now().Unix()
	status, err := p.Status(t.Context(), donationChannel, token("lightning", 250000, now-1))
	if err != nil || status.Status != "review" || requests.Load() != 0 {
		t.Fatal("expired receipt should stop locally")
	}
	for _, receipt := range []string{token("lightning", 1000, now+60), token("onchain", 250000, now+60)} {
		status, err = p.Status(t.Context(), donationChannel, receipt)
		if err != nil || status.Status != "review" {
			t.Fatal("changed invoice terms confirmed")
		}
	}
	receipt := token("lightning", 250000, now+60)
	other := donationStore{storeBinding: store.storeBinding}
	other.ServerURL = "https://new.example"
	if _, ok := other.readReceipt(receipt); ok {
		t.Fatal("receipt followed provider change")
	}
}

func TestBTCPayUniqueSettledEvidence(t *testing.T) {
	var invoice providerInvoice
	if err := json.Unmarshal([]byte(settledExample), &invoice); err != nil {
		t.Fatal(err)
	}
	a := invoice.PaymentMethods[0].Payments[0]
	a.Value = domain.MustParseMoney("0.00125")
	b := a
	b.ID = "payment2"
	b.ReceivedDate = 113
	invoice.PaymentMethods[0].Payments[0] = a
	invoice.PaymentMethods[0].Payments = append(invoice.PaymentMethods[0].Payments, b)
	if r, ok := settled(invoice); !ok || r.Sats != 250000 || r.ReceivedAt != 113 {
		t.Fatal("distinct partial payments not reconciled")
	}
	for _, id := range []string{"", a.ID} {
		invoice.PaymentMethods[0].Payments[1].ID = id
		if _, ok := settled(invoice); ok {
			t.Fatal("missing or duplicate payment identity counted")
		}
	}
	b.Value = domain.MustParseMoney("0.00126")
	invoice.PaymentMethods[0].Payments[1] = b
	invoice.PaidAmount = domain.MustParseMoney("0.00251")
	invoice.AdditionalStatus = "PaidOver"
	if r, ok := settled(invoice); !ok || r.Sats != 251000 {
		t.Fatal("overpayment not reconciled")
	}
}
