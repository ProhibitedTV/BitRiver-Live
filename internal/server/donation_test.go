package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bitriver-live/internal/domain"
	"bitriver-live/internal/service"
	"bitriver-live/internal/storage"
)

type fixtureInvoices struct{}

func (fixtureInvoices) Methods(domain.Channel) []string { return []string{"lightning"} }
func (fixtureInvoices) Issue(_ context.Context, _ domain.Channel, m string, n int64) (service.DonationInvoice, error) {
	if m != "lightning" || n != 500 {
		return service.DonationInvoice{}, service.ErrDonationInvalid
	}
	return service.DonationInvoice{Sats: n, Method: m, Receipt: "test-receipt"}, nil
}
func (fixtureInvoices) Status(_ context.Context, _ domain.Channel, id string) (service.DonationStatus, error) {
	if id != "test-receipt" {
		return service.DonationStatus{}, errors.New("private upstream response")
	}
	return service.DonationStatus{Status: "processing"}, nil
}
func (fixtureInvoices) Recent(context.Context, domain.Channel) ([]service.DonationReceipt, error) {
	return []service.DonationReceipt{{ID: "owner-only", Sats: 500, Method: "lightning", ReceivedAt: 300}}, nil
}

func TestDonationInvoiceRoutes(t *testing.T) {
	h, db := newTestHandler(t)
	owner, err := db.CreateUser(storage.CreateUserParams{DisplayName: "Creator", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := db.CreateUser(storage.CreateUserParams{DisplayName: "Viewer", Email: "user@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := db.CreateChannel(owner.ID, "Channel", "Games", nil)
	if err != nil {
		t.Fatal(err)
	}
	ownerToken, _, err := h.Sessions.Create(owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	otherToken, _, err := h.Sessions.Create(viewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(h, Config{})
	if err != nil {
		t.Fatal(err)
	}
	root := "/api/channels/" + ch.ID
	base := root + "/monetization/donations"
	const issue = `{"method":"lightning","sats":500}`
	send := func(method, path, body, session string, want int, fragment string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: session})
		}
		rec := httptest.NewRecorder()
		srv.httpServer.Handler.ServeHTTP(rec, req)
		response := rec.Body.String()
		if rec.Code != want || !strings.Contains(response, fragment) || strings.Contains(response, "private upstream") || (session != ownerToken && strings.Contains(response, "owner-only")) {
			t.Errorf("%s %s want %d got %d %.250s", method, path, want, rec.Code, response)
		}
		if want < 300 && strings.HasPrefix(path, base) && !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Error("invoice data cacheable")
		}
	}
	send("POST", base, issue, "", 404, "")
	h.Donations = fixtureInvoices{}
	send("GET", root+"/playback", "", "", 200, `"donationMethods":["lightning"]`)
	send("POST", base, issue, "", 201, "test-receipt")
	send("POST", base+"/status", `{"receipt":"test-receipt"}`, "", 200, "processing")
	send("POST", base+"/status", `{"receipt":"bad"}`, "", 502, "")
	send("POST", base, `{"method":"lightning","sats":500,"status":"confirmed"}`, "", 400, "")
	send("POST", base, issue, ownerToken, 403, "")
	send("POST", base+"/status", issue, otherToken, 403, "")
	send("POST", base+"/status/", issue, otherToken, 403, "")
	send("POST", base+"/store/", issue, "", 401, "")
	send("POST", base+"/other", issue, "", 401, "")
	send("POST", root+"/monetization/tips", issue, "", 401, "")
	send("GET", base, "", "", 401, "")
	send("GET", base, "", otherToken, 403, "")
	send("GET", base, "", ownerToken, 200, "owner-only")
	// Four creation requests reached middleware above, including the disabled
	// store and invalid requests. Exhausting this budget still permits polling.
	for range 6 {
		send("POST", base, issue, "", 201, "test-receipt")
	}
	send("POST", base, issue, "", 429, "too many donation requests")
	send("POST", base+"/", issue, ownerToken, 429, "too many donation requests")
	send("POST", base+"/status/", `{"receipt":"test-receipt"}`, "", 200, "processing")
	send("POST", base+"/status", `{"receipt":"test-receipt"}`, "", 200, "processing")
	send("GET", base, "", ownerToken, 200, "owner-only")
}
