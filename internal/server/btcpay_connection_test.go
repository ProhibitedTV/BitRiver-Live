package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"bitriver-live/internal/auth"
	"bitriver-live/internal/domain"
	"bitriver-live/internal/service"
	"bitriver-live/internal/storage"
)

func TestBTCPayCreatorControls(t *testing.T) {
	h, db := newTestHandler(t)
	owner, err := db.CreateUser(storage.CreateUserParams{DisplayName: "Owner", Email: "creator@example.test", Roles: []string{"creator"}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateUser(storage.CreateUserParams{DisplayName: "Other", Email: "other@example.test", Roles: []string{"admin"}})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := db.CreateChannel(owner.ID, "Channel", "Music", nil)
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := h.Sessions.Create(owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	unrelated, _, err := h.Sessions.Create(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	pay := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/api-keys/current" {
			t.Error("unverified provider request")
		}
		http.Error(w, "sensitive provider details", 403)
	}))
	defer pay.Close()
	cfg := `{"apiOrigin":"https://live.example.org","servers":["` + pay.URL + `"]}`
	h.Donations, err = service.NewCreatorStores(nil, t.TempDir(), strings.NewReader(cfg), pay.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(h, Config{RateLimit: RateLimitConfig{LoginLimit: 2, LoginWindow: time.Minute}})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/channels/" + ch.ID + "/monetization/donations/store"
	send := func(method, body, token, csrf string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "bitriver_session", Value: token})
		}
		if csrf != "" {
			r.AddCookie(&http.Cookie{Name: csrfCookieName, Value: csrf})
			r.Header.Set(csrfHeaderName, csrf)
		}
		rec := httptest.NewRecorder()
		srv.httpServer.Handler.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("%s expected %d got %d %s", method, want, rec.Code, rec.Body)
		}
		return rec
	}
	begin := `{"action":"begin","server":"` + pay.URL + `"}`
	send("GET", "", "", "", 401)
	send("GET", "", unrelated, "", 403)
	send("POST", begin, "", "", 401)
	send("POST", begin, session, "", 403)
	initial := send("GET", "", session, "", 200)
	csrf := findCSRFCookie(t, initial.Result().Cookies()).Value
	send("POST", begin, unrelated, csrf, 403)
	if !strings.Contains(initial.Body.String(), `"phase":"enrollment"`) {
		t.Fatal("missing enrollment guidance for new creator")
	}
	send("POST", begin, session, csrf, 403)
	secret, err := auth.GenerateMFASecret()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertMFASettings(domain.MFASettings{UserID: owner.ID, Enabled: true, Secret: secret}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(send("GET", "", session, "", 200).Body.String(), `"phase":"available"`) {
		t.Fatal("expected approval after enrollment")
	}
	send("POST", `{"action":"begin","server":"https://unknown.example"}`, session, csrf, 409)
	rec := send("POST", begin, session, csrf, 200)
	var proof *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "__Host-bitriver_store" {
			proof = c
		}
	}
	if proof == nil || !proof.Secure || !proof.HttpOnly || proof.Path != "/" || proof.SameSite != http.SameSiteNoneMode || strings.Contains(rec.Body.String(), proof.Value) {
		t.Fatal("missing private browser proof")
	}
	var grant service.StoreApproval
	if json.Unmarshal(rec.Body.Bytes(), &grant) != nil {
		t.Fatal("missing approval link")
	}
	u, _ := url.Parse(grant.URL)
	callback := u.Query().Get("redirect")
	post := func(origin string, cookie *http.Cookie, destination ...string) {
		t.Helper()
		r := httptest.NewRequest("POST", callback, strings.NewReader("apiKey=fake-unapproved-fixture"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		if len(destination) > 0 {
			r.Header.Set("Sec-Fetch-Mode", "navigate")
			r.Header.Set("Sec-Fetch-Dest", destination[0])
		}
		r.AddCookie(&http.Cookie{Name: "bitriver_session", Value: session})
		if cookie != nil {
			r.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		srv.httpServer.Handler.ServeHTTP(rec, r)
		if rec.Code != 400 || rec.Header().Get("Access-Control-Allow-Origin") != "" || strings.Contains(rec.Body.String(), "fake-unapproved-fixture") || strings.Contains(rec.Body.String(), "sensitive") {
			t.Fatalf("unexpected callback: %d", rec.Code)
		}
	}
	post("https://untrusted.example", proof)
	post("null", proof)
	post("null", proof, "iframe")
	post("null", nil, "document")
	post(pay.URL, nil)
	if !strings.Contains(send("GET", "", session, "", 200).Body.String(), "waiting") {
		t.Fatal("bad callback consumed request")
	}
	post("null", proof, "document")
	if !strings.Contains(send("GET", "", session, "", 200).Body.String(), "failed") {
		t.Fatal("valid form did not reach check")
	}
	post(pay.URL, proof)
	for _, want := range []int{403, 403, 429} {
		send("POST", `{"action":"activate","reference":"stale","code":"invalid"}`, session, csrf, want)
	}
}
