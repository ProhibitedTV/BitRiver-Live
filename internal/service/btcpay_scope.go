package service

import (
	"context"
	"time"
)

// invoiceScope only accepts the exact pair of invoice permissions for one
// store. The key response can contain credentials. Never log or return it.
func (s *donationStore) invoiceScope(ctx context.Context) string {
	var key struct{ Permissions []string }
	if s.greenfield(ctx, "/api/v1/api-keys/current", nil, &key) != nil {
		return ""
	}
	return storeScope(key.Permissions)
}

// Use the same check for operator files, encrypted links and new grants.
// On expiry, concurrent callers share a check and cannot use a stale result.
func (s *donationStore) requireInvoiceScope(ctx context.Context) error {
	for {
		s.mu.Lock()
		if time.Now().Before(s.scopeUntil) {
			allowed := s.scopeOK
			s.mu.Unlock()
			if !allowed {
				return ErrDonationUnavailable
			}
			return nil
		}
		if ready := s.refreshing; ready != nil {
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return ErrDonationUnavailable
			case <-ready:
				continue
			}
		}
		s.refreshing = make(chan struct{})
		s.mu.Unlock()

		scope := s.invoiceScope(ctx)
		allowed := scope != "" && scope == s.StoreID
		s.mu.Lock()
		s.scopeOK = allowed
		if allowed {
			s.scopeUntil = time.Now().Add(time.Minute)
		} else if ctx.Err() == nil {
			s.scopeUntil = time.Now().Add(5 * time.Second)
		}
		close(s.refreshing)
		s.refreshing = nil
		s.mu.Unlock()
		if !allowed {
			return ErrDonationUnavailable
		}
		return nil
	}
}
