package server

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

type donationOperation uint8

const (
	noDonation donationOperation = iota
	issueInvoice
	pollInvoice
	maxDonationClients = 8192
)

// Keep the budget and optional-session rules on the same two public routes.
func guestDonationOperation(r *http.Request) donationOperation {
	if r.Method != http.MethodPost {
		return noDonation
	}
	tail, ok := strings.CutPrefix(r.URL.Path, "/api/channels/")
	id, action, _ := strings.Cut(tail, "/")
	if !ok || id == "" {
		return noDonation
	}
	// ChannelByID discards empty trailing path segments.
	switch strings.TrimRight(action, "/") {
	case "monetization/donations":
		return issueInvoice
	case "monetization/donations/status":
		return pollInvoice
	}
	return noDonation
}

// A client shares one fixed minute across channels. Reserve separate capacity
// for viewers already waiting for settlement. Never evict an active counter.
type donationBudgets struct {
	mu          sync.Mutex
	clients     map[string]*donationWindow
	nextCleanup time.Time
}

type donationWindow struct {
	until         time.Time
	issued, polls int
}

// retryAfter returns zero when allowed. Bound both memory and sweep frequency.
func (d *donationBudgets) retryAfter(ip string, op donationOperation, now time.Time) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.clients == nil {
		d.clients = make(map[string]*donationWindow)
	}
	if !now.Before(d.nextCleanup) {
		for key, w := range d.clients {
			if !now.Before(w.until) {
				delete(d.clients, key)
			}
		}
		d.nextCleanup = now.Add(5 * time.Second)
	}
	w := d.clients[ip]
	if w == nil || !now.Before(w.until) {
		if w == nil && len(d.clients) >= maxDonationClients {
			return d.nextCleanup.Sub(now)
		}
		w = &donationWindow{until: now.Add(time.Minute)}
		d.clients[ip] = w
	}
	switch op {
	case issueInvoice:
		if w.issued >= 10 {
			return w.until.Sub(now)
		}
		w.issued++
	case pollInvoice:
		if w.polls >= 120 {
			return w.until.Sub(now)
		}
		w.polls++
	}
	return 0
}
