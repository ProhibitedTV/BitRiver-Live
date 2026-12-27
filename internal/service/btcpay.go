package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bitriver-live/internal/domain"
)

// DonationInvoices uses a separate provider ledger. Viewer tip references
// and generic payment callbacks never participate in these confirmations.
type DonationInvoices interface {
	Methods(domain.Channel) []string
	Issue(context.Context, domain.Channel, string, int64) (DonationInvoice, error)
	Status(context.Context, domain.Channel, string) (DonationStatus, error)
	Recent(context.Context, domain.Channel) ([]DonationReceipt, error)
}

type DonationInvoice struct {
	Receipt     string `json:"receipt"`
	Method      string `json:"method"`
	Sats        int64  `json:"sats"`
	Destination string `json:"destination"`
	ExpiresAt   int64  `json:"expiresAt"`
}
type DonationStatus struct {
	Status string `json:"status"`
}
type DonationReceipt struct {
	ID         string `json:"id"`
	Method     string `json:"method"`
	Sats       int64  `json:"sats"`
	ReceivedAt int64  `json:"receivedAt"`
}

var (
	ErrDonationUnavailable = errors.New("donation provider unavailable")
	ErrDonationDisabled    = errors.New("donation invoices are not enabled")
	ErrDonationInvalid     = errors.New("invalid donation request")
	ErrDonationBusy        = errors.New("too many donation requests")
	invoiceIDPattern       = regexp.MustCompile("^[a-zA-Z0-9_-]{1,100}$")
)

// A store binding is operator-supplied. Neither a channel profile nor the
// invoice request can select the server, credentials or recipient.
type storeBinding struct {
	ChannelID string   `json:"channelId"`
	OwnerID   string   `json:"ownerId"`
	ServerURL string   `json:"serverUrl"`
	StoreID   string   `json:"storeId"`
	APIKey    string   `json:"apiKey"`
	Methods   []string `json:"methods"`
}
type donationStore struct {
	reference string
	probe     bool
	storeBinding
	client *http.Client
	slots  chan struct{}
	mu     sync.Mutex
	window time.Time
	issued int
	// These fields share mu with the invoice budget. No lock spans network I/O.
	scopeUntil time.Time
	scopeOK    bool
	refreshing chan struct{}
}

type BTCPay struct {
	stores map[string]*donationStore
	links  sync.Map // channel ID to immutable dashboard store, operator entries take precedence
}

func btcpayClient(transport http.RoundTripper) *http.Client {
	return &http.Client{Timeout: 8 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func NewBTCPay(config io.Reader, transport http.RoundTripper) (*BTCPay, error) {
	var settings []storeBinding
	dec := json.NewDecoder(config)
	dec.DisallowUnknownFields()
	if dec.Decode(&settings) != nil || dec.Decode(new(any)) != io.EOF || len(settings) == 0 {
		return nil, errors.New("expected a nonempty BTCPay store list")
	}
	client := btcpayClient(transport)
	provider := &BTCPay{stores: make(map[string]*donationStore)}
	for i, cfg := range settings {
		bad := fmt.Errorf("invalid BTCPay store entry %d", i+1)
		origin, err := url.Parse(cfg.ServerURL)
		if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil || (origin.Path != "" && origin.Path != "/") || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
			return nil, bad
		}
		cfg.ServerURL = "https://" + origin.Host
		if !invoiceIDPattern.MatchString(cfg.ChannelID) || !invoiceIDPattern.MatchString(cfg.OwnerID) || !invoiceIDPattern.MatchString(cfg.StoreID) || !validStoreKey(cfg.APIKey) || provider.stores[cfg.ChannelID] != nil {
			return nil, bad
		}
		if len(cfg.Methods) == 0 {
			cfg.Methods = []string{"lightning"}
		}
		for j, m := range cfg.Methods {
			if methodID(m) == "" || slices.Contains(cfg.Methods[:j], m) {
				return nil, bad
			}
		}
		provider.stores[cfg.ChannelID] = &donationStore{storeBinding: cfg, client: client, slots: make(chan struct{}, 16)}
	}
	return provider, nil
}

func methodID(method string) string {
	switch method {
	case "lightning":
		return "BTC-LN"
	case "onchain":
		return "BTC-CHAIN"
	}
	return ""
}

func (p *BTCPay) store(channel domain.Channel) *donationStore {
	s := p.stores[channel.ID]
	if s == nil {
		if value, ok := p.links.Load(channel.ID); ok {
			s = value.(*donationStore)
		}
	}
	if s == nil || s.OwnerID != channel.OwnerID {
		return nil
	}
	return s
}
func (p *BTCPay) Methods(channel domain.Channel) []string {
	if s := p.store(channel); s != nil {
		return slices.Clone(s.Methods)
	}
	return nil
}

func (s *donationStore) request(ctx context.Context, path string, body any, out any) error {
	if err := s.requireInvoiceScope(ctx); err != nil {
		return err
	}
	return s.greenfield(ctx, "/api/v1/stores/"+s.StoreID+"/invoices"+path, body, out)
}
func (s *donationStore) greenfield(ctx context.Context, path string, body any, out any) error {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return ErrDonationBusy
	}
	method := http.MethodGet
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return ErrDonationInvalid
		}
		reader = bytes.NewReader(data)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, s.ServerURL+path, reader)
	if err != nil {
		return ErrDonationUnavailable
	}
	req.Header.Set("Authorization", "token "+s.APIKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := s.client.Do(req)
	if err != nil {
		return ErrDonationUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		s.mu.Lock()
		s.scopeOK = false
		s.scopeUntil = time.Now().Add(5 * time.Second)
		s.mu.Unlock()
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return ErrDonationUnavailable
	}
	// Never forward payment-provider errors, headers or extra fields.
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, out) != nil {
		return ErrDonationUnavailable
	}
	return nil
}

type providerInvoice struct {
	ID               string
	StoreID          string
	Metadata         struct{ OrderID, BitriverMethod string }
	Currency         string
	Amount           domain.Money
	PaidAmount       domain.Money
	Status           string
	AdditionalStatus string
	ExpirationTime   int64
	Archived         bool
	PaymentMethods   []providerMethod
}
type providerMethod struct {
	PaymentMethodID string
	Activated       bool
	Destination     string
	Due             domain.Money
	Payments        []struct {
		ID           string
		Status       string
		Value        domain.Money
		ReceivedDate int64
	}
}

func (s *donationStore) order() string {
	if s.probe {
		return "bitriver-check:" + s.reference
	}
	return "bitriver:" + s.ChannelID + ":" + s.OwnerID
}
func (s *donationStore) matches(v providerInvoice) bool {
	return invoiceIDPattern.MatchString(v.ID) && v.StoreID == s.StoreID && v.Currency == "BTC" && v.Amount.MinorUnits() > 0 && v.Amount.MinorUnits() <= 2100000000000000 && !v.Archived &&
		v.Metadata.OrderID == s.order() && methodID(v.Metadata.BitriverMethod) != ""
}

// A status receipt is a short-lived read capability, independent of the
// provider's payment expiry. Keep it useful during on-chain settlement.
const receiptLifetime = 24 * time.Hour

type receiptTerms struct {
	id, method  string
	sats, until int64
}

func (s *donationStore) receipt(terms receiptTerms) string {
	payload := fmt.Sprintf("%s.%s.%d.%d", terms.id, terms.method, terms.sats, terms.until)
	mac := hmac.New(sha256.New, []byte(s.APIKey))
	fmt.Fprintf(mac, "bitriver-status-v2\n%s\n%s\n%s\n%s", s.ServerURL, s.StoreID, s.order(), payload)
	return payload + "." + hex.EncodeToString(mac.Sum(nil))
}

func (s *donationStore) readReceipt(value string) (receiptTerms, bool) {
	if len(value) > 256 {
		return receiptTerms{}, false
	}
	parts := strings.Split(value, ".")
	if len(parts) != 5 || !invoiceIDPattern.MatchString(parts[0]) || methodID(parts[1]) == "" {
		return receiptTerms{}, false
	}
	sats, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || sats <= 0 || sats > 2100000000000000 {
		return receiptTerms{}, false
	}
	until, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		return receiptTerms{}, false
	}
	terms := receiptTerms{id: parts[0], method: parts[1], sats: sats, until: until}
	return terms, hmac.Equal([]byte(value), []byte(s.receipt(terms)))
}

func (s *donationStore) allowIssue() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.window) >= time.Minute {
		s.window = time.Now()
		s.issued = 0
	}
	if s.issued >= 60 {
		return false
	}
	s.issued++
	return true
}

func (p *BTCPay) Issue(ctx context.Context, channel domain.Channel, method string, sats int64) (DonationInvoice, error) {
	var result DonationInvoice
	s := p.store(channel)
	if s == nil {
		return result, ErrDonationDisabled
	}
	if !slices.Contains(s.Methods, method) || sats <= 0 || sats > 2100000000000000 {
		return result, ErrDonationInvalid
	}
	if !s.allowIssue() {
		return result, ErrDonationBusy
	}
	payload := map[string]any{
		"amount": domain.NewMoneyFromMinorUnits(sats).DecimalString(), "currency": "BTC",
		"metadata": map[string]string{"orderId": s.order(), "bitriverMethod": method},
		"checkout": map[string]any{"paymentMethods": []string{methodID(method)}, "lazyPaymentMethods": false, "paymentTolerance": 0},
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var v providerInvoice
	if err := s.request(ctx, "", payload, &v); err != nil {
		return result, err
	}
	if !s.matches(v) || v.Metadata.BitriverMethod != method || v.Amount.MinorUnits() != sats || v.Status != "New" {
		return result, ErrDonationUnavailable
	}
	var methods []providerMethod
	if err := s.request(ctx, "/"+v.ID+"/payment-methods", nil, &methods); err != nil {
		return result, err
	}
	if len(methods) != 1 || !methods[0].Activated || methods[0].PaymentMethodID != methodID(method) || methods[0].Due.MinorUnits() != sats || v.ExpirationTime <= time.Now().Unix() {
		return result, ErrDonationUnavailable
	}
	dest := methods[0].Destination
	if method == "lightning" {
		if !domain.ValidLightningRequest(dest, sats) {
			return result, ErrDonationUnavailable
		}
	} else if !domain.ValidBitcoinAddress(dest) {
		return result, ErrDonationUnavailable
	}
	if p.store(channel) != s {
		return result, ErrDonationDisabled
	}
	terms := receiptTerms{id: v.ID, method: method, sats: sats, until: time.Now().Add(receiptLifetime).Unix()}
	return DonationInvoice{Receipt: s.receipt(terms), Sats: sats, Method: method, Destination: dest, ExpiresAt: v.ExpirationTime}, nil
}

// Accept a receipt only when the provider reports both a fully settled
// invoice and matching settled payment evidence. Exclude manual overrides.
func settled(v providerInvoice) (DonationReceipt, bool) {
	var empty DonationReceipt
	if v.Status != "Settled" || (v.AdditionalStatus != "None" && v.AdditionalStatus != "PaidOver") || v.PaidAmount.MinorUnits() < v.Amount.MinorUnits() {
		return empty, false
	}
	var received, paid int64
	seen := make(map[string]bool)
	for _, pm := range v.PaymentMethods {
		if pm.PaymentMethodID != methodID(v.Metadata.BitriverMethod) {
			continue
		}
		for _, payment := range pm.Payments {
			if payment.Status != "Settled" || payment.Value.MinorUnits() <= 0 || payment.ReceivedDate <= 0 {
				continue
			}
			// A payment ID identifies one provider ledger entry even if
			// the response repeats the entry in another payment method row.
			if strings.TrimSpace(payment.ID) == "" || seen[payment.ID] || payment.Value.MinorUnits() > 2100000000000000-paid {
				return empty, false
			}
			seen[payment.ID] = true
			paid += payment.Value.MinorUnits()
			received = max(received, payment.ReceivedDate)
		}
	}
	if paid < v.PaidAmount.MinorUnits() || received == 0 {
		return empty, false
	}
	return DonationReceipt{ID: v.ID, Method: v.Metadata.BitriverMethod, Sats: v.PaidAmount.MinorUnits(), ReceivedAt: received}, true
}

func (p *BTCPay) Status(ctx context.Context, channel domain.Channel, receipt string) (DonationStatus, error) {
	var result DonationStatus
	s := p.store(channel)
	if s == nil {
		return result, ErrDonationDisabled
	}
	terms, ok := s.readReceipt(receipt)
	if !ok {
		return result, ErrDonationInvalid
	}
	if time.Now().Unix() >= terms.until {
		return DonationStatus{Status: "review"}, nil
	}
	id := terms.id
	var v providerInvoice
	if err := s.request(ctx, "/"+id+"?includePaymentMethods=true", nil, &v); err != nil {
		return result, err
	}
	if p.store(channel) != s {
		return result, ErrDonationDisabled
	}
	if v.ID != id || !s.matches(v) {
		return result, ErrDonationUnavailable
	}
	if v.Amount.MinorUnits() != terms.sats || v.Metadata.BitriverMethod != terms.method {
		return DonationStatus{Status: "review"}, nil
	}
	result.Status = "pending"
	if _, ok := settled(v); ok {
		result.Status = "confirmed"
	} else {
		switch v.Status {
		case "Expired", "Invalid":
			result.Status = "expired"
		case "Processing":
			result.Status = "processing"
		case "Settled":
			result.Status = "review"
		case "New":
			if v.PaidAmount.MinorUnits() > 0 {
				result.Status = "review"
			}
		default:
			return DonationStatus{}, ErrDonationUnavailable
		}
	}
	return result, nil
}

func (p *BTCPay) Recent(ctx context.Context, channel domain.Channel) ([]DonationReceipt, error) {
	s := p.store(channel)
	if s == nil {
		return nil, ErrDonationDisabled
	}
	var rows []providerInvoice
	path := "?status=Settled&take=50&includePaymentMethods=true&orderId=" + url.QueryEscape(s.order())
	if err := s.request(ctx, path, nil, &rows); err != nil {
		return nil, err
	}
	if p.store(channel) != s {
		return nil, ErrDonationDisabled
	}
	if rows == nil {
		return nil, ErrDonationUnavailable
	}
	receipts := make([]DonationReceipt, 0, len(rows))
	seen := make(map[string]bool)
	for _, v := range rows {
		if !s.matches(v) || seen[v.ID] {
			continue
		}
		if item, ok := settled(v); ok {
			receipts = append(receipts, item)
			seen[v.ID] = true
		}
	}
	sort.SliceStable(receipts, func(i, j int) bool { return receipts[i].ReceivedAt > receipts[j].ReceivedAt })
	return receipts, nil
}
