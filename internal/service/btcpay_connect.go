package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"bitriver-live/internal/domain"
)

const BTCPayCallback = "/api/btcpay/authorize"
const (
	createInvoicePermission = "btcpay.store.cancreateinvoice"
	viewInvoicesPermission  = "btcpay.store.canviewinvoices"
)

var ErrConnectionInvalid = errors.New("invalid or expired store connection")
var ErrStoreCheck = errors.New("could not verify store permissions and Lightning invoicing")

type ConnectionInfo struct {
	Phase     string   `json:"phase"`
	Servers   []string `json:"servers,omitempty"`
	Server    string   `json:"server,omitempty"`
	StoreID   string   `json:"storeId,omitempty"`
	Reference string   `json:"reference,omitempty"`
}
type StoreApproval struct {
	URL     string `json:"url"`
	Browser string `json:"-"`
}
type StoreConnections interface {
	Info(domain.Channel, string) ConnectionInfo
	Begin(domain.Channel, string, string) (StoreApproval, error)
	Approve(context.Context, string, string, string, string) error
	Update(domain.Channel, string, string, string) error
}

type grant struct {
	channel                         domain.Channel
	session, browser                [32]byte
	server, state, phase, reference string
	expires                         time.Time
	candidate                       *donationStore
	timer                           *time.Timer
}
type CreatorStores struct {
	*BTCPay
	origins   []string
	callback  string
	transport http.RoundTripper
	vault     *storeVault
	mu        sync.Mutex
	pending   map[string]*grant
}

func httpsOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && raw == "https://"+u.Host && u.User == nil && !strings.ContainsAny(raw, "\\%?#")
}

type creatorSettings struct {
	APIOrigin string   `json:"apiOrigin"`
	Servers   []string `json:"servers"`
}

func parseCreatorSettings(config io.Reader) (creatorSettings, error) {
	var cfg creatorSettings
	dec := json.NewDecoder(config)
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF || !httpsOrigin(cfg.APIOrigin) || len(cfg.Servers) == 0 {
		return creatorSettings{}, ErrConnectionInvalid
	}
	for i, server := range cfg.Servers {
		if !httpsOrigin(server) || server == cfg.APIOrigin || slices.Contains(cfg.Servers[:i], server) {
			return creatorSettings{}, ErrConnectionInvalid
		}
	}
	return cfg, nil
}

// The owner selects a preapproved origin. A browser request never controls the
// destination host, callback origin, path, redirects or requested permissions.
func NewCreatorStores(base *BTCPay, root string, config io.Reader, transport http.RoundTripper) (*CreatorStores, error) {
	cfg, err := parseCreatorSettings(config)
	if err != nil {
		return nil, err
	}
	vault, err := openVault(root)
	if err != nil {
		return nil, err
	}
	if base == nil {
		base = &BTCPay{}
	}
	// Do not mutate the operator provider if recovery fails partway through.
	p := &CreatorStores{BTCPay: &BTCPay{stores: base.stores}, vault: vault, origins: cfg.Servers, callback: cfg.APIOrigin + BTCPayCallback, transport: transport, pending: make(map[string]*grant)}
	err = vault.load(func(cfg storeBinding) error {
		if !slices.Contains(p.origins, cfg.ServerURL) || p.stores[cfg.ChannelID] != nil {
			return nil
		}
		item, err := p.createStore(cfg)
		if err != nil {
			return err
		}
		p.links.Store(cfg.ChannelID, item)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

func validCreatorBinding(cfg storeBinding) bool {
	return invoiceIDPattern.MatchString(cfg.ChannelID) && invoiceIDPattern.MatchString(cfg.OwnerID) && invoiceIDPattern.MatchString(cfg.StoreID) && validStoreKey(cfg.APIKey)
}

func (p *CreatorStores) createStore(cfg storeBinding) (*donationStore, error) {
	if !validCreatorBinding(cfg) {
		return nil, ErrConnectionInvalid
	}
	cfg.Methods = []string{"lightning"}
	return &donationStore{storeBinding: cfg, client: btcpayClient(p.transport), slots: make(chan struct{}, 16), reference: rand.Text()}, nil
}

func validStoreKey(token string) bool {
	if len(token) < 16 || len(token) > 1024 {
		return false
	}
	for _, ch := range token {
		if ch < 33 || ch > 126 {
			return false
		}
	}
	return true
}

// dropGrant is called with mu held. Do not keep an approved but unclaimed
// credential in memory until another creator happens to visit the dashboard.
func (p *CreatorStores) dropGrant(id string) {
	if g := p.pending[id]; g != nil {
		if g.timer != nil {
			g.timer.Stop()
		}
		g.candidate = nil
		delete(p.pending, id)
	}
}

func (p *CreatorStores) cleanup() {
	now := time.Now()
	for id, g := range p.pending {
		if !now.Before(g.expires) {
			p.dropGrant(id)
		}
	}
}
func (g *grant) belongsTo(ch domain.Channel, session string) bool {
	return g != nil && session != "" && g.channel.OwnerID == ch.OwnerID && g.session == sha256.Sum256([]byte(session))
}

func (p *CreatorStores) Info(ch domain.Channel, session string) ConnectionInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cleanup()
	if p.stores[ch.ID] != nil {
		return ConnectionInfo{Phase: "managed"}
	}
	if s := p.store(ch); s != nil {
		return ConnectionInfo{Phase: "connected", Server: s.ServerURL, StoreID: s.StoreID, Reference: s.reference}
	}
	if g := p.pending[ch.ID]; g.belongsTo(ch, session) {
		info := ConnectionInfo{Phase: g.phase, Server: g.server, Reference: g.reference}
		if g.candidate != nil {
			info.StoreID = g.candidate.StoreID
		}
		return info
	}
	return ConnectionInfo{Phase: "available", Servers: slices.Clone(p.origins)}
}

func (p *CreatorStores) Begin(ch domain.Channel, session, server string) (StoreApproval, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cleanup()
	if session == "" || !slices.Contains(p.origins, server) || p.stores[ch.ID] != nil || p.store(ch) != nil {
		return StoreApproval{}, ErrConnectionInvalid
	}
	if len(p.pending) >= 1024 {
		return StoreApproval{}, ErrDonationBusy
	}
	browser := rand.Text()
	g := &grant{channel: domain.Channel{ID: ch.ID, OwnerID: ch.OwnerID}, server: server, session: sha256.Sum256([]byte(session)), browser: sha256.Sum256([]byte(browser)), state: rand.Text(), reference: rand.Text(), phase: "waiting", expires: time.Now().Add(10 * time.Minute)}
	p.dropGrant(ch.ID)
	p.pending[ch.ID] = g
	g.timer = time.AfterFunc(time.Until(g.expires), func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.pending[ch.ID] == g {
			p.dropGrant(ch.ID)
		}
	})
	query := url.Values{
		"applicationName": {"BitRiver Live"},
		"permissions":     {createInvoicePermission, viewInvoicesPermission},
		"selectiveStores": {"true"}, "strict": {"true"},
		"redirect": {p.callback + "?state=" + g.state},
	}
	return StoreApproval{URL: server + "/api-keys/authorize?" + query.Encode(), Browser: browser}, nil
}

// Claim once before network I/O. Callback input can only stage a candidate.
// Activation requires the original authenticated session and a fresh challenge.
func (p *CreatorStores) claim(state, browser, origin string) *grant {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cleanup()
	digest := sha256.Sum256([]byte(browser))
	for _, g := range p.pending {
		if g.phase == "waiting" && g.state == state && (g.server == origin || origin == "null") && subtle.ConstantTimeCompare(digest[:], g.browser[:]) == 1 {
			g.phase = "checking"
			return g
		}
	}
	return nil
}
func (p *CreatorStores) Approve(ctx context.Context, state, browser, origin, token string) error {
	g := p.claim(state, browser, origin)
	if g == nil {
		return ErrConnectionInvalid
	}
	item, err := p.verify(ctx, g, token)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cleanup()
	if p.pending[g.channel.ID] != g {
		return ErrConnectionInvalid
	}
	if err != nil {
		g.phase = "failed"
		return ErrStoreCheck
	}
	g.phase = "ready"
	g.candidate = item
	return nil
}

func storeScope(permissions []string) string {
	if len(permissions) != 2 {
		return ""
	}
	_, id, ok := strings.Cut(permissions[0], ":")
	if !ok || !invoiceIDPattern.MatchString(id) || !slices.Contains(permissions, createInvoicePermission+":"+id) || !slices.Contains(permissions, viewInvoicesPermission+":"+id) {
		return ""
	}
	return id
}

func (p *CreatorStores) verify(ctx context.Context, g *grant, token string) (*donationStore, error) {
	if !validStoreKey(token) {
		return nil, ErrStoreCheck
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cfg := storeBinding{ServerURL: g.server, ChannelID: g.channel.ID, OwnerID: g.channel.OwnerID, APIKey: token}
	check := donationStore{storeBinding: cfg, client: btcpayClient(p.transport), slots: make(chan struct{}, 1)}
	cfg.StoreID = check.invoiceScope(ctx)
	item, err := p.createStore(cfg)
	if err != nil {
		return nil, err
	}
	// Issue and re-read a disposable, unpaid invoice. Never send funds or
	// expose the probe to a donor. The owner's store stays inactive until confirmed.
	item.probe = true
	item.scopeOK = true
	item.scopeUntil = time.Now().Add(time.Minute)
	probe := BTCPay{stores: map[string]*donationStore{cfg.ChannelID: item}}
	invoice, err := probe.Issue(ctx, g.channel, "lightning", 1000)
	if err != nil {
		return nil, err
	}
	state, err := probe.Status(ctx, g.channel, invoice.Receipt)
	if err != nil || state.Status != "pending" {
		return nil, ErrStoreCheck
	}
	return p.createStore(cfg)
}

func (p *CreatorStores) Update(ch domain.Channel, session, action, ref string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cleanup()
	if p.stores[ch.ID] != nil || session == "" || ref == "" {
		return ErrConnectionInvalid
	}
	if action == "disconnect" {
		s := p.store(ch)
		if s == nil || s.reference != ref {
			return ErrConnectionInvalid
		}
		if err := p.vault.remove(ch.ID); err != nil {
			return err
		}
		p.links.Delete(ch.ID)
		p.dropGrant(ch.ID)
		return nil
	}
	g := p.pending[ch.ID]
	if !g.belongsTo(ch, session) || g.reference != ref {
		return ErrConnectionInvalid
	}
	switch action {
	case "activate":
		if g.phase != "ready" || g.candidate == nil || p.store(ch) != nil {
			return ErrConnectionInvalid
		}
		if err := p.vault.save(g.candidate.storeBinding); err != nil {
			return err
		}
		p.links.Store(ch.ID, g.candidate)
	case "cancel":
	default:
		return ErrConnectionInvalid
	}
	p.dropGrant(ch.ID)
	return nil
}
