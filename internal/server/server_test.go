package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bitriver-live/internal/api"
	"bitriver-live/internal/auth"
	"bitriver-live/internal/chat"
	"bitriver-live/internal/domain"
	"bitriver-live/internal/observability/metrics"
	"bitriver-live/internal/service"
	"bitriver-live/internal/storage"
	"bitriver-live/web"
)

type apiErrorResponse struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeAPIError(t *testing.T, body []byte) apiErrorResponse {
	t.Helper()
	var resp apiErrorResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return resp
}

type errorFS struct {
	err error
}

func (e errorFS) Open(string) (fs.File, error) {
	if e.err == nil {
		return nil, fs.ErrNotExist
	}
	return nil, e.err
}

func newTestHandler(t *testing.T) (*api.Handler, *storage.Storage) {
	t.Helper()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store.json")
	store, err := storage.NewStorage(storePath)
	if err != nil {
		t.Fatalf("NewStorage error: %v", err)
	}
	sessions := auth.NewSessionManager(time.Hour)
	useCases := service.NewStoreUseCases(store)
	return api.NewHandler(api.Dependencies{Sessions: sessions, AuthUsersService: useCases, ChannelsService: useCases, UploadsService: useCases, RecordingsService: useCases, ChatModerationService: useCases, LegalService: service.NewLegalService(store), StreamsService: useCases, ProfilesService: useCases, AnalyticsService: useCases, SystemService: useCases, MonetizationService: useCases, PaymentService: service.NewPaymentService(store, nil)}), store
}

func findSessionCookie(t *testing.T, cookies []*http.Cookie) *http.Cookie {
	t.Helper()
	for _, cookie := range cookies {
		if cookie.Name == "bitriver_session" {
			return cookie
		}
	}
	t.Fatalf("session cookie not found: %v", cookies)
	return nil
}

func findCSRFCookie(t *testing.T, cookies []*http.Cookie) *http.Cookie {
	t.Helper()
	for _, cookie := range cookies {
		if cookie.Name == csrfCookieName {
			return cookie
		}
	}
	t.Fatalf("csrf cookie not found: %v", cookies)
	return nil
}

func TestNewReturnsErrorWhenHandlerNil(t *testing.T) {
	t.Parallel()

	srv, err := New(nil, Config{})
	if err == nil {
		t.Fatalf("expected error when handler is nil, got server: %#v", srv)
	}
}

func TestSessionCookieSecureModeApplied(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)

	_, err := New(handler, Config{Addr: ":0", SessionCookieSecureMode: api.SessionCookieSecureAlways})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/auth/login", nil)
	rec := httptest.NewRecorder()

	handler.RefreshSessionCookie(rec, req, "token", time.Now().Add(time.Hour))

	cookie := findSessionCookie(t, rec.Result().Cookies())
	if !cookie.Secure {
		t.Fatal("expected session cookie to be secure when production mode forces secure cookies")
	}
}

func TestNewAppliesHandlerConfiguration(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	allowSelfSignup := false
	secrets := map[string]string{"stripe": "secret"}

	_, err := New(handler, Config{
		OAuth:                   nil,
		AllowSelfSignup:         &allowSelfSignup,
		SRSHookToken:            "hook-token",
		PaymentWebhookSecrets:   secrets,
		UploadMaxBytes:          2048,
		SessionCookieCrossSite:  true,
		SessionCookieSecureMode: api.SessionCookieSecureAlways,
	})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	if handler.AllowSelfSignup {
		t.Fatal("expected allow self-signup to be disabled by config")
	}
	if handler.SRSHookToken != "hook-token" {
		t.Fatalf("expected SRS hook token to be applied, got %q", handler.SRSHookToken)
	}
	if handler.WebhookSecrets["stripe"] != "secret" {
		t.Fatalf("expected webhook secrets to be applied, got %#v", handler.WebhookSecrets)
	}
	if handler.UploadMaxBytes != 2048 {
		t.Fatalf("expected upload max bytes to be applied, got %d", handler.UploadMaxBytes)
	}
	if handler.SessionCookiePolicy.SameSite != http.SameSiteNoneMode {
		t.Fatalf("expected cross-site SameSite policy, got %v", handler.SessionCookiePolicy.SameSite)
	}
	if handler.SessionCookiePolicy.SecureMode != api.SessionCookieSecureAlways {
		t.Fatalf("expected cross-site secure mode to force always, got %v", handler.SessionCookiePolicy.SecureMode)
	}
}

func TestNewRegistersKeyRoutes(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	origin, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatalf("parse viewer origin: %v", err)
	}
	srv, err := New(handler, Config{ViewerOrigin: origin})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	tests := []struct {
		name string
		path string
		code int
	}{
		{name: "health", path: "/healthz", code: http.StatusOK},
		{name: "metrics", path: "/metrics", code: http.StatusOK},
		{name: "api status", path: "/api/status", code: http.StatusUnauthorized},
		{name: "viewer auth", path: "/api/viewer/me", code: http.StatusOK},
		{name: "static route", path: "/static/does-not-exist.js", code: http.StatusNotFound},
		{name: "root redirect", path: "/", code: http.StatusTemporaryRedirect},
		{name: "admin", path: "/admin", code: http.StatusOK},
		{name: "viewer proxy", path: "/viewer", code: http.StatusBadGateway},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()

			srv.httpServer.Handler.ServeHTTP(rec, req)

			if rec.Code != tc.code {
				t.Fatalf("expected status %d for %s, got %d", tc.code, tc.path, rec.Code)
			}
		})
	}
}

func TestNewRegistersCanonicalSRSHookRoutes(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	srv, err := New(handler, Config{SRSHookToken: "hook-token"})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	for _, event := range []string{"connect", "publish", "unpublish", "play", "stop", "forward"} {
		t.Run(event, func(t *testing.T) {
			body := fmt.Sprintf(`{"action":"on_%s"}`, event)
			req := httptest.NewRequest(http.MethodPost, "/api/ingest/srs/"+event+"?token=hook-token", strings.NewReader(body))
			rec := httptest.NewRecorder()

			srv.httpServer.Handler.ServeHTTP(rec, req)

			if event == "connect" {
				if rec.Code != http.StatusOK {
					t.Fatalf("expected connect status 200, got %d: %s", rec.Code, rec.Body.String())
				}
				return
			}
			if rec.Code != http.StatusNotFound {
				t.Fatalf("expected routed lifecycle hook to reject missing stream with 404, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestRootFallsBackToControlCenterWithoutViewerOrigin(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	srv, err := New(handler, Config{})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected control center response on root without viewer origin, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "BitRiver Live Control Center") {
		t.Fatalf("expected control center markup in response, got %q", rec.Body.String())
	}
}

func TestRootRedirectsToViewerWhenViewerOriginConfigured(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	origin, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatalf("parse viewer origin: %v", err)
	}
	srv, err := New(handler, Config{ViewerOrigin: origin})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("expected root redirect when viewer origin configured, got %d", rec.Code)
	}
	if location := rec.Header().Get("Location"); location != "/viewer" {
		t.Fatalf("expected root redirect to /viewer, got %q", location)
	}
}

func TestSignupRouteRedirectsIntoViewerOverlayWhenViewerOriginConfigured(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	origin, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatalf("parse viewer origin: %v", err)
	}
	srv, err := New(handler, Config{ViewerOrigin: origin})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/signup?next=%2Fviewer%2Fbrowse%3Fq%3Dmusic&mfa=verify", nil)
	rec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("expected signup redirect when viewer origin configured, got %d", rec.Code)
	}

	location := rec.Header().Get("Location")
	if location == "" {
		t.Fatal("expected redirect location")
	}
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parse redirect location: %v", err)
	}
	if parsed.Path != "/viewer/browse" {
		t.Fatalf("expected redirect to land on viewer route, got %q", parsed.Path)
	}
	query := parsed.Query()
	if query.Get("auth") != "signin" {
		t.Fatalf("expected auth=signin, got %q", query.Get("auth"))
	}
	if query.Get("mfa") != "verify" {
		t.Fatalf("expected mfa=verify, got %q", query.Get("mfa"))
	}
	if query.Get("next") != "/viewer/browse?q=music" {
		t.Fatalf("expected next to preserve viewer return path, got %q", query.Get("next"))
	}
}

func TestViewerSignInReturnsOnlyToExactAdminRoute(t *testing.T) {
	t.Parallel()
	for _, next := range []string{"/admin", "/admin/", "/admin?next=/viewer", "/admin#extra", "/administration", "/api/status", "//example.org/admin", "https://example.org/admin"} {
		req := httptest.NewRequest(http.MethodGet, "/signup?next="+url.QueryEscape(next), nil)
		rec := httptest.NewRecorder()
		viewerSignupRedirectHandler().ServeHTTP(rec, req)
		want := "/viewer?auth=signin"
		if next == "/admin" {
			want += "&next=%2Fadmin"
		}
		if got := rec.Header().Get("Location"); got != want || rec.Code != http.StatusTemporaryRedirect {
			t.Errorf("next=%q: got %d %q, want redirect to %q", next, rec.Code, got, want)
		}
	}
}

func TestAdminRouteServesControlCenter(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	srv, err := New(handler, Config{})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	rec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected admin route to serve control center, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "BitRiver Live Control Center") {
		t.Fatalf("expected control center markup in response, got %q", rec.Body.String())
	}
}

func TestSignupRouteReflectsAllowSelfSignupConfiguration(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name            string
		allowSelfSignup bool
		wantAttribute   string
	}{
		{name: "disabled", allowSelfSignup: false, wantAttribute: `data-allow-self-signup="false"`},
		{name: "enabled", allowSelfSignup: true, wantAttribute: `data-allow-self-signup="true"`},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			handler, _ := newTestHandler(t)
			srv, err := New(handler, Config{AllowSelfSignup: &tc.allowSelfSignup})
			if err != nil {
				t.Fatalf("New returned error: %v", err)
			}

			req := httptest.NewRequest(http.MethodGet, "/signup", nil)
			rec := httptest.NewRecorder()
			srv.httpServer.Handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected signup page response, got %d", rec.Code)
			}

			body := rec.Body.String()
			if !strings.Contains(body, tc.wantAttribute) {
				t.Fatalf("expected signup page to include %q, got %q", tc.wantAttribute, body)
			}

			loginIndex := strings.Index(body, `<form id="login-form"`)
			signupIndex := strings.Index(body, `<section id="signup-card"`)
			if loginIndex == -1 || signupIndex == -1 {
				t.Fatalf("expected signup page to include both login and signup sections, got %q", body)
			}
			if loginIndex > signupIndex {
				t.Fatalf("expected sign-in form to appear before signup card, got %q", body)
			}
		})
	}
}

func TestSignupRouteIncludesBootstrapAdminOperatorHint(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	srv, err := New(handler, Config{})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/signup", nil)
	rec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected signup page response, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "sign in at /admin") {
		t.Fatalf("expected signup page to point operators at /admin, got %q", body)
	}
	if !strings.Contains(body, "deployment .env file") {
		t.Fatalf("expected signup page to mention the deployment .env file, got %q", body)
	}
}

func TestSignupRouteIncludesViewerContinuityScaffold(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	srv, err := New(handler, Config{})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/signup", nil)
	rec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected signup page response, got %d", rec.Code)
	}

	body := rec.Body.String()
	checks := []string{
		`class="auth-stage auth-stage--modal"`,
		`class="auth-modal__surface"`,
		"Log in to BitRiver Live",
		"Continue where you left off",
		`id="auth-destination-path"`,
		`data-auth-return-link`,
		`data-auth-mode="signin"`,
	}
	for _, check := range checks {
		if !strings.Contains(body, check) {
			t.Fatalf("expected signup page to include %q, got %q", check, body)
		}
	}
}

func TestViewerMeRouteReturnsAuthenticatedViewerWhenSessionCookieIsPresent(t *testing.T) {
	t.Parallel()

	handler, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser error: %v", err)
	}
	token, _, err := handler.Sessions.Create(user.ID)
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}

	srv, err := New(handler, Config{})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/viewer/me", nil)
	req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: token})
	rec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected viewer auth response, got %d", rec.Code)
	}

	var payload struct {
		AllowSelfSignup bool `json:"allowSelfSignup"`
		User            *struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
		} `json:"user"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&payload); err != nil {
		t.Fatalf("decode viewer auth payload: %v", err)
	}
	if payload.User == nil {
		t.Fatal("expected authenticated viewer payload")
	}
	if payload.User.ID != user.ID {
		t.Fatalf("expected user %q, got %q", user.ID, payload.User.ID)
	}
	if payload.User.DisplayName != user.DisplayName {
		t.Fatalf("expected display name %q, got %q", user.DisplayName, payload.User.DisplayName)
	}
}

func TestMiddlewareAllowsCSRFPreflightAndProtectsActualRequest(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	srv, err := New(handler, Config{CORS: CORSConfig{ViewerOrigins: []string{"https://viewer.example"}}})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	preflightReq := httptest.NewRequest(http.MethodOptions, "/api/users", nil)
	preflightReq.Header.Set("Origin", "https://viewer.example")
	preflightReq.Header.Set("Access-Control-Request-Method", http.MethodPost)
	preflightReq.Header.Set("Access-Control-Request-Headers", csrfHeaderName)
	preflightRec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(preflightRec, preflightReq)

	if preflightRec.Code != http.StatusNoContent || preflightRec.Header().Get("Access-Control-Allow-Origin") != "https://viewer.example" || preflightRec.Header().Get("Access-Control-Allow-Headers") != csrfHeaderName {
		t.Fatal("allowed viewer preflight did not authorize the CSRF header")
	}
	if preflightRec.Header().Get("X-Request-Id") != "" {
		t.Fatal("preflight unexpectedly reached request handlers")
	}

	authReq := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	authRec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(authRec, authReq)

	if authRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected unauthorized response for protected route, got %d", authRec.Code)
	}
	if authRec.Header().Get("X-Request-Id") != "" {
		t.Fatal("expected request id middleware not to run on auth rejection")
	}

	healthReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	healthRec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(healthRec, healthReq)

	if healthRec.Header().Get("X-Request-Id") == "" {
		t.Fatal("expected request id header when request reaches inner chain")
	}
}

func TestAuthMiddlewareAcceptsCookie(t *testing.T) {
	handler, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Tester",
		Email:       "tester@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser error: %v", err)
	}
	token, _, err := handler.Sessions.Create(user.ID)
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		ctxUser, ok := api.UserFromContext(r.Context())
		if !ok {
			t.Fatal("expected user in context")
		}
		if ctxUser.ID != user.ID {
			t.Fatalf("expected user %s, got %s", user.ID, ctxUser.ID)
		}
	})

	req := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: token})
	rec := httptest.NewRecorder()

	authMiddleware(handler, next).ServeHTTP(rec, req)

	if !nextCalled {
		t.Fatal("expected middleware to call next handler")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
}

func TestAuthMiddlewareRejectsMissingSession(t *testing.T) {
	handler, _ := newTestHandler(t)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("unexpected call to next handler")
	})

	req := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	rec := httptest.NewRecorder()

	authMiddleware(handler, next).ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", rec.Code)
	}
	resp := decodeAPIError(t, rec.Body.Bytes())
	if resp.Error.Message == "" {
		t.Fatal("expected error message in response")
	}
}

func TestAuthMiddlewareAllowsOnlyExactSignedUploadMediaGET(t *testing.T) {
	handler, _ := newTestHandler(t)
	tests := []struct {
		name     string
		method   string
		path     string
		wantNext bool
		wantCode int
	}{
		{
			name:     "exact media get",
			method:   http.MethodGet,
			path:     "/api/uploads/upload-123/media?token=media-token",
			wantNext: true,
			wantCode: http.StatusNoContent,
		},
		{
			name:     "upload metadata remains protected",
			method:   http.MethodGet,
			path:     "/api/uploads/upload-123",
			wantNext: false,
			wantCode: http.StatusUnauthorized,
		},
		{
			name:     "nested suffix remains protected",
			method:   http.MethodGet,
			path:     "/api/uploads/upload-123/media/extra",
			wantNext: false,
			wantCode: http.StatusUnauthorized,
		},
		{
			name:     "media mutation remains protected",
			method:   http.MethodPost,
			path:     "/api/uploads/upload-123/media?token=media-token",
			wantNext: false,
			wantCode: http.StatusUnauthorized,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			nextCalled := false
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				nextCalled = true
				w.WriteHeader(http.StatusNoContent)
			})
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()

			authMiddleware(handler, next).ServeHTTP(rec, req)

			if nextCalled != tc.wantNext {
				t.Fatalf("expected nextCalled=%t, got %t", tc.wantNext, nextCalled)
			}
			if rec.Code != tc.wantCode {
				t.Fatalf("expected status %d, got %d", tc.wantCode, rec.Code)
			}
		})
	}
}

func TestCanonicalSRSHookRoutesBypassBrowserSession(t *testing.T) {
	handler, _ := newTestHandler(t)

	for _, event := range []string{"connect", "publish", "unpublish", "play", "stop", "forward"} {
		t.Run(event, func(t *testing.T) {
			nextCalled := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nextCalled = true
				w.WriteHeader(http.StatusAccepted)
			})
			req := httptest.NewRequest(http.MethodPost, "/api/ingest/srs/"+event, nil)
			rec := httptest.NewRecorder()

			authMiddleware(handler, next).ServeHTTP(rec, req)

			if !nextCalled {
				t.Fatal("expected SRS hook request to bypass browser session authentication")
			}
			if rec.Code != http.StatusAccepted {
				t.Fatalf("expected status 202, got %d", rec.Code)
			}
		})
	}
}

func TestModerationAutoModRouteRequiresAuth(t *testing.T) {
	handler, _ := newTestHandler(t)

	srv, err := New(handler, Config{Addr: ":0"})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/moderation/automod", nil)
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", rec.Code)
	}
}

func TestAuthMiddlewareAllowsExpiredSessionOnOptionalRoutes(t *testing.T) {
	handler, store := newTestHandler(t)
	owner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Owner",
		Email:       "owner@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser error: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("CreateChannel error: %v", err)
	}
	token, _, err := handler.Sessions.Create(owner.ID)
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}
	if err := handler.Sessions.Revoke(token); err != nil {
		t.Fatalf("Revoke session: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/channels/%s", channel.ID), nil)
	req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: token})
	rec := httptest.NewRecorder()

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		handler.ChannelByID(w, r)
	})

	authMiddleware(handler, next).ServeHTTP(rec, req)

	if !nextCalled {
		t.Fatal("expected middleware to call next handler")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	cleared := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == "bitriver_session" {
			if c.MaxAge == -1 {
				cleared = true
			} else {
				t.Fatalf("expected session cookie to be cleared, got MaxAge=%d", c.MaxAge)
			}
		}
	}
	if !cleared {
		t.Fatal("expected response to clear session cookie")
	}
}

func TestAuthMiddlewareAllowsUnauthenticatedProfileGet(t *testing.T) {
	handler, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser error: %v", err)
	}

	profilePath := fmt.Sprintf("/api/profiles/%s", user.ID)

	getNextCalled := false
	getNext := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		getNextCalled = true
		handler.ProfileByID(w, r)
	})

	getReq := httptest.NewRequest(http.MethodGet, profilePath, nil)
	getRec := httptest.NewRecorder()

	authMiddleware(handler, getNext).ServeHTTP(getRec, getReq)

	if !getNextCalled {
		t.Fatal("expected middleware to call next handler for profile GET")
	}
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", getRec.Code)
	}

	putNextCalled := false
	putNext := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		putNextCalled = true
		handler.ProfileByID(w, r)
	})

	putReq := httptest.NewRequest(http.MethodPut, profilePath, strings.NewReader(`{}`))
	putRec := httptest.NewRecorder()

	authMiddleware(handler, putNext).ServeHTTP(putRec, putReq)

	if putNextCalled {
		t.Fatal("expected middleware not to call next handler for profile PUT without auth")
	}
	if putRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", putRec.Code)
	}
}

func TestAuthMiddlewareAllowsUnauthenticatedPublicDirectoryRoutes(t *testing.T) {
	handler, _ := newTestHandler(t)

	tests := []struct {
		path     string
		wantCode int
		wantNext bool
	}{
		{path: "/api/directory", wantCode: http.StatusNoContent, wantNext: true},
		{path: "/api/directory/featured", wantCode: http.StatusNoContent, wantNext: true},
		{path: "/api/directory/recommended", wantCode: http.StatusNoContent, wantNext: true},
		{path: "/api/directory/live", wantCode: http.StatusNoContent, wantNext: true},
		{path: "/api/directory/trending", wantCode: http.StatusNoContent, wantNext: true},
		{path: "/api/directory/categories", wantCode: http.StatusNoContent, wantNext: true},
		{path: "/api/directory/following", wantCode: http.StatusUnauthorized, wantNext: false},
	}

	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			nextCalled := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nextCalled = true
				w.WriteHeader(http.StatusNoContent)
			})

			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()

			authMiddleware(handler, next).ServeHTTP(rec, req)

			if nextCalled != tc.wantNext {
				t.Fatalf("expected nextCalled=%t, got %t", tc.wantNext, nextCalled)
			}
			if rec.Code != tc.wantCode {
				t.Fatalf("expected status %d, got %d", tc.wantCode, rec.Code)
			}
		})
	}
}

func TestAuthMiddlewareRejectsInvalidSession(t *testing.T) {
	handler, _ := newTestHandler(t)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("unexpected call to next handler")
	})

	req := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: "expired-token"})
	rec := httptest.NewRecorder()

	authMiddleware(handler, next).ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", rec.Code)
	}
}

func TestAuthMiddlewareAllowsExpiredSessionOnPublicDirectoryRoute(t *testing.T) {
	handler, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser error: %v", err)
	}
	token, _, err := handler.Sessions.Create(user.ID)
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}
	if err := handler.Sessions.Revoke(token); err != nil {
		t.Fatalf("Revoke session: %v", err)
	}

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/directory/featured", nil)
	req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: token})
	rec := httptest.NewRecorder()

	authMiddleware(handler, next).ServeHTTP(rec, req)

	if !nextCalled {
		t.Fatal("expected middleware to call next handler")
	}
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d", rec.Code)
	}
	cleared := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == "bitriver_session" {
			if c.MaxAge == -1 {
				cleared = true
			} else {
				t.Fatalf("expected session cookie to be cleared, got MaxAge=%d", c.MaxAge)
			}
		}
	}
	if !cleared {
		t.Fatal("expected response to clear session cookie")
	}
}

func TestServerCookieMutationsRequireCSRFAndAuditUser(t *testing.T) {
	h, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer", Email: "assembled@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := h.Sessions.Create(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	srv, err := New(h, Config{AuditLogger: slog.New(slog.NewJSONHandler(&log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path string, cookie *http.Cookie, header string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: token})
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if header != "" {
			req.Header.Set(csrfHeaderName, header)
		}
		rec := httptest.NewRecorder()
		srv.httpServer.Handler.ServeHTTP(rec, req)
		return rec
	}
	bootstrap := send("GET", "/api/viewer/me", nil, "")
	csrf := findCSRFCookie(t, bootstrap.Result().Cookies())
	if csrf.Value == "" || csrf.Value != bootstrap.Header().Get(csrfHeaderName) {
		t.Fatal("missing CSRF bootstrap")
	}
	for _, tc := range []struct {
		method, path, header string
		want                 int
	}{
		{"POST", "/api/auth/mfa/disable", "", 403},
		{"POST", "/api/channels", "", 403},
		{"DELETE", "/api/auth/session", "wrong", 403},
		{"DELETE", "/api/auth/session", csrf.Value, 204},
	} {
		log.Reset()
		got := send(tc.method, tc.path, csrf, tc.header)
		if got.Code != tc.want || !strings.Contains(log.String(), "\"user_id\":\""+user.ID+"\"") || strings.Contains(log.String(), token) {
			t.Errorf("%s status=%d audit=%s", tc.path, got.Code, log.String())
		}
	}
}

func TestServerMFAAccountBudgetFollowsResolvedUser(t *testing.T) {
	h, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer", Email: "challenge@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := h.MFAChallenges.Create(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(h, Config{RateLimit: RateLimitConfig{LoginLimit: 1, LoginWindow: time.Minute}})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{400, 429} {
		body, _ := json.Marshal(map[string]string{"token": token, "code": "synthetic"})
		req := httptest.NewRequest("POST", "/api/auth/mfa/verify", bytes.NewReader(body))
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", i+1)
		req.AddCookie(&http.Cookie{Name: "bitriver_mfa_challenge", Value: fmt.Sprintf("other-%d", i)})
		rec := httptest.NewRecorder()
		srv.httpServer.Handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("status %d, want %d", rec.Code, want)
		}
	}
}

func TestCSRFMiddlewareAcceptsValidToken(t *testing.T) {
	handler, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{DisplayName: "CSRF", Email: "csrf@example.com"})
	if err != nil {
		t.Fatalf("CreateUser error: %v", err)
	}
	sessionToken, _, err := handler.Sessions.Create(user.ID)
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/users", nil)
	req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: sessionToken})
	req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "csrf-token"})
	req.Header.Set(csrfHeaderName, "csrf-token")

	rec := httptest.NewRecorder()
	authMiddleware(handler, csrfMiddleware(handler, nil, nil, next)).ServeHTTP(rec, req)

	if !nextCalled {
		t.Fatal("expected next handler to be called")
	}
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d", rec.Code)
	}
}

func TestCSRFMiddlewareRejectsMissingOrInvalidToken(t *testing.T) {
	handler, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{DisplayName: "CSRF", Email: "csrf-invalid@example.com"})
	if err != nil {
		t.Fatalf("CreateUser error: %v", err)
	}
	sessionToken, _, err := handler.Sessions.Create(user.ID)
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}

	t.Run("missing token", func(t *testing.T) {
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("unexpected call to next handler")
		})
		req := httptest.NewRequest(http.MethodDelete, "/api/users/123", nil)
		req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: sessionToken})
		rec := httptest.NewRecorder()

		authMiddleware(handler, csrfMiddleware(handler, nil, nil, next)).ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected status 403, got %d", rec.Code)
		}
		_ = findCSRFCookie(t, rec.Result().Cookies())
	})

	t.Run("invalid token", func(t *testing.T) {
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("unexpected call to next handler")
		})
		req := httptest.NewRequest(http.MethodPatch, "/api/users/123", strings.NewReader(`{}`))
		req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: sessionToken})
		req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "valid"})
		req.Header.Set(csrfHeaderName, "invalid")
		rec := httptest.NewRecorder()

		authMiddleware(handler, csrfMiddleware(handler, nil, nil, next)).ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected status 403, got %d", rec.Code)
		}
	})
}

func TestCSRFMiddlewareDeniesWhenTokenGenerationFails(t *testing.T) {
	handler, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{DisplayName: "CSRF", Email: "csrf-fail@example.com"})
	if err != nil {
		t.Fatalf("CreateUser error: %v", err)
	}
	sessionToken, _, err := handler.Sessions.Create(user.ID)
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}

	csrfTokenGenerator = func() (string, error) {
		return "", errors.New("boom")
	}
	t.Cleanup(func() {
		csrfTokenGenerator = generateCSRFToken
	})

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("unexpected call to next handler")
	})
	req := httptest.NewRequest(http.MethodPost, "/api/users", nil)
	req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: sessionToken})
	rec := httptest.NewRecorder()

	authMiddleware(handler, csrfMiddleware(handler, nil, nil, next)).ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d", rec.Code)
	}
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == csrfCookieName {
			t.Fatalf("expected no csrf cookie to be set, got %v", cookie)
		}
	}
}

func TestCSRFMiddlewareBypassesTokenFailureForBearerAndExemptPaths(t *testing.T) {
	handler, _ := newTestHandler(t)
	csrfTokenGenerator = func() (string, error) {
		return "", errors.New("boom")
	}
	t.Cleanup(func() {
		csrfTokenGenerator = generateCSRFToken
	})

	t.Run("bearer auth bypass", func(t *testing.T) {
		nextCalled := false
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nextCalled = true
			w.WriteHeader(http.StatusNoContent)
		})
		req := httptest.NewRequest(http.MethodPost, "/api/users", nil)
		req = req.WithContext(api.ContextWithUser(req.Context(), domain.User{ID: "svc"}))
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()

		csrfMiddleware(handler, nil, nil, next).ServeHTTP(rec, req)

		if !nextCalled {
			t.Fatal("expected next handler to be called")
		}
		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected status 204, got %d", rec.Code)
		}
	})

	t.Run("exempt path bypass", func(t *testing.T) {
		nextCalled := false
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nextCalled = true
			w.WriteHeader(http.StatusAccepted)
		})
		req := httptest.NewRequest(http.MethodPost, "/api/payments/webhooks/stripe", nil)
		req = req.WithContext(api.ContextWithUser(req.Context(), domain.User{ID: "svc"}))
		rec := httptest.NewRecorder()

		csrfMiddleware(handler, nil, nil, next).ServeHTTP(rec, req)

		if !nextCalled {
			t.Fatal("expected next handler to be called")
		}
		if rec.Code != http.StatusAccepted {
			t.Fatalf("expected status 202, got %d", rec.Code)
		}
	})
}

func TestCSRFMiddlewareSkipsSafeMethodsAndBearerAuth(t *testing.T) {
	handler, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{DisplayName: "CSRF", Email: "csrf-safe@example.com"})
	if err != nil {
		t.Fatalf("CreateUser error: %v", err)
	}
	sessionToken, _, err := handler.Sessions.Create(user.ID)
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}

	t.Run("safe method", func(t *testing.T) {
		nextCalled := false
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nextCalled = true
			w.WriteHeader(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodGet, "/api/users", nil)
		req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: sessionToken})
		rec := httptest.NewRecorder()

		authMiddleware(handler, csrfMiddleware(handler, nil, nil, next)).ServeHTTP(rec, req)

		if !nextCalled {
			t.Fatal("expected next handler to be called")
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", rec.Code)
		}
	})

	t.Run("bearer auth", func(t *testing.T) {
		nextCalled := false
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nextCalled = true
			w.WriteHeader(http.StatusNoContent)
		})
		req := httptest.NewRequest(http.MethodPost, "/api/users", nil)
		req.Header.Set("Authorization", "Bearer "+sessionToken)
		rec := httptest.NewRecorder()

		authMiddleware(handler, csrfMiddleware(handler, nil, nil, next)).ServeHTTP(rec, req)

		if !nextCalled {
			t.Fatal("expected next handler to be called")
		}
		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected status 204, got %d", rec.Code)
		}
	})
}

func TestCSRFMiddlewareAllowsWebhookAndSRSPaths(t *testing.T) {
	handler, _ := newTestHandler(t)

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusAccepted)
	})

	for _, path := range []string{"/api/ingest/srs-hook", "/api/ingest/srs/publish", "/api/ingest/srs/forward", "/api/payments/webhooks/stripe"} {
		t.Run(path, func(t *testing.T) {
			nextCalled = false
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req = req.WithContext(api.ContextWithUser(req.Context(), domain.User{ID: "svc"}))
			rec := httptest.NewRecorder()

			csrfMiddleware(handler, nil, nil, next).ServeHTTP(rec, req)

			if !nextCalled {
				t.Fatal("expected next handler to be called")
			}
			if rec.Code != http.StatusAccepted {
				t.Fatalf("expected status 202, got %d", rec.Code)
			}
		})
	}
}

func TestClientIPResolverIgnoresForwardedByDefault(t *testing.T) {
	resolver, err := newClientIPResolver(RateLimitConfig{})
	if err != nil {
		t.Fatalf("newClientIPResolver error: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "198.51.100.10:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.5")
	ip, source := resolver.ClientIPFromRequest(req)
	if ip != "198.51.100.10" {
		t.Fatalf("expected remote addr, got %q", ip)
	}
	if source != ipSourceRemoteAddr {
		t.Fatalf("expected source %q, got %q", ipSourceRemoteAddr, source)
	}
}

func TestClientIPResolverTrustsForwardedWhenEnabled(t *testing.T) {
	resolver, err := newClientIPResolver(RateLimitConfig{TrustForwardedHeaders: true})
	if err != nil {
		t.Fatalf("newClientIPResolver error: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "192.0.2.10:1111"
	req.Header.Set("X-Forwarded-For", "203.0.113.5, 10.0.0.1")
	ip, source := resolver.ClientIPFromRequest(req)
	if ip != "10.0.0.1" {
		t.Fatalf("expected nearest forwarded ip, got %q", ip)
	}
	if source != ipSourceXForwardedFor {
		t.Fatalf("expected source %q, got %q", ipSourceXForwardedFor, source)
	}
}

func TestClientIPResolverTrustedProxyCIDR(t *testing.T) {
	resolver, err := newClientIPResolver(RateLimitConfig{TrustedProxies: []string{"10.0.0.0/8"}})
	if err != nil {
		t.Fatalf("newClientIPResolver error: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.1.2.3:5555"
	req.Header.Set("X-Real-IP", "203.0.113.10")
	ip, source := resolver.ClientIPFromRequest(req)
	if ip != "203.0.113.10" {
		t.Fatalf("expected real ip header, got %q", ip)
	}
	if source != ipSourceXRealIP {
		t.Fatalf("expected source %q, got %q", ipSourceXRealIP, source)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "198.51.100.20:4444"
	req2.Header.Set("X-Forwarded-For", "203.0.113.11")
	ip2, source2 := resolver.ClientIPFromRequest(req2)
	if ip2 != "198.51.100.20" {
		t.Fatalf("expected remote addr for untrusted proxy, got %q", ip2)
	}
	if source2 != ipSourceRemoteAddr {
		t.Fatalf("expected source %q, got %q", ipSourceRemoteAddr, source2)
	}
}

func TestSPAHandlerServesSignup(t *testing.T) {
	staticFS, err := web.Static()
	if err != nil {
		t.Fatalf("Static error: %v", err)
	}
	index, err := fs.ReadFile(staticFS, "index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}

	handler := spaHandler(staticFS, index, http.FileServer(http.FS(staticFS)), nil, nil, "")

	req := httptest.NewRequest(http.MethodGet, "/signup", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<form id="signup-form"`) {
		t.Fatalf("expected signup form markup in response, got %q", body)
	}
}

func TestSPAHandlerLogsUnexpectedErrors(t *testing.T) {
	unexpectedErr := errors.New("unexpected open failure")
	staticFS := errorFS{err: unexpectedErr}
	index := []byte("index")
	buf := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{AddSource: false}))

	handler := spaHandler(staticFS, index, http.FileServer(http.FS(staticFS)), logger, nil, "")

	req := httptest.NewRequest(http.MethodGet, "/broken", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500, got %d", rec.Code)
	}
	resp := decodeAPIError(t, rec.Body.Bytes())
	if resp.Error.Message != http.StatusText(http.StatusInternalServerError) {
		t.Fatalf("expected generic error message, got %q", resp.Error.Message)
	}
	if strings.Contains(rec.Body.String(), unexpectedErr.Error()) {
		t.Fatalf("response leaked internal error: %q", rec.Body.String())
	}

	logLine := strings.TrimSpace(buf.String())
	if logLine == "" {
		t.Fatal("expected log entry for unexpected error")
	}
	var logEntry map[string]any
	if err := json.Unmarshal([]byte(logLine), &logEntry); err != nil {
		t.Fatalf("unmarshal log entry: %v", err)
	}
	if got := logEntry["path"]; got != "/broken" {
		t.Fatalf("expected path to be /broken, got %#v", got)
	}
	if got := logEntry["servePath"]; got != "broken" {
		t.Fatalf("expected servePath to be broken, got %#v", got)
	}
	if got := logEntry["reason"]; got != unexpectedErr.Error() {
		t.Fatalf("expected reason to contain error, got %#v", got)
	}
}

func TestNewRateLimiterRequiresLoginLimitInProduction(t *testing.T) {
	t.Parallel()

	if _, err := newRateLimiter(RateLimitConfig{RequireLoginProtection: true}); err == nil {
		t.Fatal("expected error when login limit is missing")
	}

	rl, err := newRateLimiter(RateLimitConfig{RequireLoginProtection: true, LoginLimit: 5, LoginWindow: time.Minute})
	if err != nil {
		t.Fatalf("unexpected error when login limit set: %v", err)
	}
	if rl == nil {
		t.Fatal("expected rate limiter instance")
	}
}

func TestRateLimitMiddlewareSpoofedHeadersIgnoredByDefault(t *testing.T) {
	rl, err := newRateLimiter(RateLimitConfig{LoginLimit: 1, LoginWindow: time.Minute})
	if err != nil {
		t.Fatalf("newRateLimiter error: %v", err)
	}
	resolver, err := newClientIPResolver(RateLimitConfig{})
	if err != nil {
		t.Fatalf("newClientIPResolver error: %v", err)
	}
	handler := rateLimitMiddleware(rl, resolver, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	req1 := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req1.RemoteAddr = "198.51.100.1:1234"
	req1.Header.Set("X-Forwarded-For", "203.0.113.1")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusNoContent {
		t.Fatalf("expected first request to succeed, got %d", rec1.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req2.RemoteAddr = "198.51.100.1:5678"
	req2.Header.Set("X-Forwarded-For", "203.0.113.2")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected second request to be throttled, got %d", rec2.Code)
	}
}

func TestRateLimitMiddlewareHonorsTrustedForwardedHeaders(t *testing.T) {
	rl, err := newRateLimiter(RateLimitConfig{LoginLimit: 1, LoginWindow: time.Minute})
	if err != nil {
		t.Fatalf("newRateLimiter error: %v", err)
	}
	resolver, err := newClientIPResolver(RateLimitConfig{TrustedProxies: []string{"10.0.0.0/8"}})
	if err != nil {
		t.Fatalf("newClientIPResolver error: %v", err)
	}
	handler := rateLimitMiddleware(rl, resolver, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	req1 := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req1.RemoteAddr = "10.1.2.3:9999"
	req1.Header.Set("X-Forwarded-For", "203.0.113.50")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusNoContent {
		t.Fatalf("expected first request to succeed, got %d", rec1.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req2.RemoteAddr = "10.1.2.3:10000"
	req2.Header.Set("X-Forwarded-For", "203.0.113.50")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected second request to be throttled, got %d", rec2.Code)
	}
}

type hijackableResponseRecorder struct {
	*httptest.ResponseRecorder
	conn      net.Conn
	rw        *bufio.ReadWriter
	handshake bytes.Buffer
	hijacked  bool
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) {
	return len(p), nil
}

func newHijackableResponseRecorder() (*hijackableResponseRecorder, net.Conn) {
	serverConn, clientConn := net.Pipe()
	recorder := &hijackableResponseRecorder{ResponseRecorder: httptest.NewRecorder(), conn: serverConn}
	writer := bufio.NewWriter(io.MultiWriter(&recorder.handshake, discardWriter{}))
	recorder.rw = bufio.NewReadWriter(bufio.NewReader(serverConn), writer)
	return recorder, clientConn
}

func (r *hijackableResponseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	r.hijacked = true
	return r.conn, r.rw, nil
}

func (r *hijackableResponseRecorder) Close() error {
	return r.conn.Close()
}

func TestChatWebsocketUpgradesThroughMiddleware(t *testing.T) {
	handler, store := newTestHandler(t)
	handler.ChatGateway = chat.NewGateway(chat.GatewayConfig{})

	user, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer", Email: "viewer@example.com"})
	if err != nil {
		t.Fatalf("CreateUser error: %v", err)
	}
	token, _, err := handler.Sessions.Create(user.ID)
	if err != nil {
		t.Fatalf("Create session: %v", err)
	}

	rl, err := newRateLimiter(RateLimitConfig{})
	if err != nil {
		t.Fatalf("newRateLimiter error: %v", err)
	}
	resolver, err := newClientIPResolver(RateLimitConfig{})
	if err != nil {
		t.Fatalf("newClientIPResolver error: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{AddSource: false}))
	auditLogger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{AddSource: false}))
	recorder := metrics.Default()

	handlerChain := http.Handler(http.HandlerFunc(handler.ChatWebsocket))
	handlerChain = securityHeadersMiddleware(SecurityConfig{}, handlerChain)
	handlerChain = requestIDMiddleware(logger, handlerChain)
	handlerChain = authMiddleware(handler, handlerChain)
	handlerChain = rateLimitMiddleware(rl, resolver, logger, handlerChain)
	handlerChain = metrics.HTTPMiddleware(recorder, handlerChain)
	handlerChain = auditMiddleware(auditLogger, resolver, handlerChain)
	handlerChain = loggingMiddleware(logger, resolver, handlerChain)

	req := httptest.NewRequest(http.MethodGet, "/api/chat/ws", nil)
	req.AddCookie(&http.Cookie{Name: "bitriver_session", Value: token})
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")

	rw, clientConn := newHijackableResponseRecorder()
	defer func() {
		_ = rw.Close()
	}()
	defer func() {
		_ = clientConn.Close()
	}()

	handlerChain.ServeHTTP(rw, req)

	if rw.Result().StatusCode == http.StatusBadRequest {
		t.Fatalf("expected websocket upgrade, got 400: %s", rw.Body.String())
	}
	if !rw.hijacked {
		t.Fatal("expected websocket handler to hijack the connection")
	}

	handshake := rw.handshake.String()
	if !strings.Contains(handshake, "101 Switching Protocols") {
		t.Fatalf("expected websocket upgrade, got %q", strings.TrimSpace(handshake))
	}
	lines := strings.Split(handshake, "\r\n")
	foundAccept := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(trimmed), strings.ToLower("Sec-WebSocket-Accept:")) {
			foundAccept = true
			break
		}
	}
	if !foundAccept {
		t.Fatalf("expected Sec-WebSocket-Accept header, got %q", handshake)
	}
}

func TestRateLimitMiddlewareAuthPaths(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		method string
		path   string
	}{
		{name: "login", method: http.MethodPost, path: "/api/auth/login"},
		{name: "signup", method: http.MethodPost, path: "/api/auth/signup"},
		{name: "session get", method: http.MethodGet, path: "/api/auth/session"},
		{name: "session delete", method: http.MethodDelete, path: "/api/auth/session"},
		{name: "oauth start", method: http.MethodPost, path: "/api/auth/oauth/provider/start"},
		{name: "oauth callback", method: http.MethodGet, path: "/api/auth/oauth/provider/callback"},
		{name: "mfa enroll", method: http.MethodPost, path: "/api/auth/mfa/enroll"},
		{name: "mfa disable", method: http.MethodPost, path: "/api/auth/mfa/disable"},
		{name: "mfa verify", method: http.MethodPost, path: "/api/auth/mfa/verify"},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rl, err := newRateLimiter(RateLimitConfig{LoginLimit: 1, LoginWindow: time.Minute})
			if err != nil {
				t.Fatalf("newRateLimiter error: %v", err)
			}

			nextCalls := 0
			handler := rateLimitMiddleware(rl, nil, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nextCalls++
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.RemoteAddr = "1.2.3.4:1234"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected first request to succeed, got %d", rec.Code)
			}
			if nextCalls != 1 {
				t.Fatalf("expected next handler to be called once, got %d", nextCalls)
			}

			retryReq := httptest.NewRequest(tc.method, tc.path, nil)
			retryReq.RemoteAddr = req.RemoteAddr
			retryRec := httptest.NewRecorder()
			handler.ServeHTTP(retryRec, retryReq)

			if retryRec.Code != http.StatusTooManyRequests {
				t.Fatalf("expected second request to be rate limited, got %d", retryRec.Code)
			}
			if retryAfter := retryRec.Header().Get("Retry-After"); retryAfter != "1" {
				t.Fatalf("expected Retry-After header to be set, got %q", retryAfter)
			}
			resp := decodeAPIError(t, retryRec.Body.Bytes())
			if resp.Error.Code != "rate_limited" {
				t.Fatalf("expected rate_limited code, got %q", resp.Error.Code)
			}
			if resp.Error.Message != "too many login attempts" {
				t.Fatalf("expected login rate limit message, got %q", resp.Error.Message)
			}
			if nextCalls != 1 {
				t.Fatalf("expected next handler to not be called after rate limiting, got %d", nextCalls)
			}
		})
	}
}

func TestRateLimitMiddlewareMFAIgnoresUnverifiedCookies(t *testing.T) {
	t.Parallel()

	rl, err := newRateLimiter(RateLimitConfig{LoginLimit: 1, LoginWindow: time.Minute})
	if err != nil {
		t.Fatalf("newRateLimiter error: %v", err)
	}

	nextCalls := 0
	handler := rateLimitMiddleware(rl, nil, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalls++
		w.WriteHeader(http.StatusOK)
	}))

	base := func(challenge string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/mfa/verify", nil)
		req.RemoteAddr = "1.2.3.4:1234"
		if challenge != "" {
			req.AddCookie(&http.Cookie{Name: "bitriver_mfa_challenge", Value: challenge})
		}
		return req
	}

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, base("challenge-a"))
	if first.Code != http.StatusOK {
		t.Fatalf("expected first challenge request to succeed, got %d", first.Code)
	}

	second := httptest.NewRecorder()
	handler.ServeHTTP(second, base("challenge-a"))
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("expected second request for same challenge to be rate limited, got %d", second.Code)
	}
	if retryAfter := second.Header().Get("Retry-After"); retryAfter != "1" {
		t.Fatalf("expected Retry-After header to be set for MFA challenge throttling, got %q", retryAfter)
	}

	third := httptest.NewRecorder()
	handler.ServeHTTP(third, base("challenge-b"))
	if third.Code != http.StatusTooManyRequests || nextCalls != 1 {
		t.Fatal("rotating the cookie reset the IP budget")
	}
}

func TestRateLimitMiddlewareGlobalLimit(t *testing.T) {
	t.Parallel()

	rl, err := newRateLimiter(RateLimitConfig{GlobalRPS: 1, GlobalBurst: 1})
	if err != nil {
		t.Fatalf("newRateLimiter error: %v", err)
	}

	nextCalls := 0
	handler := rateLimitMiddleware(rl, nil, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalls++
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	req.RemoteAddr = "5.6.7.8:9999"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected first request to succeed, got %d", rec.Code)
	}

	retryReq := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	retryReq.RemoteAddr = req.RemoteAddr
	retryRec := httptest.NewRecorder()
	handler.ServeHTTP(retryRec, retryReq)

	if retryRec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected global rate limit to trigger, got %d", retryRec.Code)
	}

	resp := decodeAPIError(t, retryRec.Body.Bytes())
	if resp.Error.Code != "rate_limited" {
		t.Fatalf("expected rate_limited code for global limit, got %q", resp.Error.Code)
	}
	if resp.Error.Message != "global rate limit exceeded" {
		t.Fatalf("expected global rate limit message, got %q", resp.Error.Message)
	}

	if nextCalls != 1 {
		t.Fatalf("expected next handler to be called once, got %d", nextCalls)
	}
}

type rateLimiterTestClock struct {
	now time.Time
}

func newRateLimiterTestClock() *rateLimiterTestClock {
	return &rateLimiterTestClock{now: time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)}
}

func (c *rateLimiterTestClock) Now() time.Time {
	return c.now
}

func (c *rateLimiterTestClock) Advance(d time.Duration) {
	c.now = c.now.Add(d)
}

func TestRateLimiterAllowLoginBehaviorUnchanged(t *testing.T) {
	t.Parallel()

	rl, err := newRateLimiter(RateLimitConfig{LoginLimit: 1, LoginWindow: time.Minute})
	if err != nil {
		t.Fatalf("newRateLimiter error: %v", err)
	}

	allowed, retryAfter, err := rl.AllowLogin(context.Background(), "198.51.100.10")
	if err != nil {
		t.Fatalf("first AllowLogin error: %v", err)
	}
	if !allowed {
		t.Fatal("expected first login attempt to be allowed")
	}
	if retryAfter != 0 {
		t.Fatalf("expected first login retryAfter to be 0, got %s", retryAfter)
	}

	allowed, retryAfter, err = rl.AllowLogin(context.Background(), "198.51.100.10")
	if err != nil {
		t.Fatalf("second AllowLogin error: %v", err)
	}
	if allowed {
		t.Fatal("expected second login attempt to be rate limited")
	}
	if retryAfter != time.Second {
		t.Fatalf("expected retryAfter to be %s, got %s", time.Second, retryAfter)
	}
}

func TestRateLimiterCleanupStaleBucketsEventually(t *testing.T) {
	t.Parallel()

	clock := newRateLimiterTestClock()
	rl, err := newRateLimiter(RateLimitConfig{LoginLimit: 5, LoginWindow: 2 * time.Second})
	if err != nil {
		t.Fatalf("newRateLimiter error: %v", err)
	}
	rl.now = clock.Now

	if _, _, err := rl.AllowLogin(context.Background(), "active"); err != nil {
		t.Fatalf("seed AllowLogin error: %v", err)
	}

	rl.loginMu.Lock()
	rl.loginBuckets["stale"] = &ipLimiter{
		bucket:   newTokenBucket(1, rl.loginLimit),
		lastSeen: clock.Now().Add(-5 * time.Second),
	}
	rl.loginMu.Unlock()

	if _, _, err := rl.AllowLogin(context.Background(), "active"); err != nil {
		t.Fatalf("second AllowLogin error: %v", err)
	}
	rl.loginMu.Lock()
	_, existsBeforeInterval := rl.loginBuckets["stale"]
	rl.loginMu.Unlock()
	if !existsBeforeInterval {
		t.Fatal("expected stale bucket to remain before cleanup interval elapses")
	}

	clock.Advance(time.Second)

	if _, _, err := rl.AllowLogin(context.Background(), "active"); err != nil {
		t.Fatalf("third AllowLogin error: %v", err)
	}
	rl.loginMu.Lock()
	_, existsAfterInterval := rl.loginBuckets["stale"]
	rl.loginMu.Unlock()
	if existsAfterInterval {
		t.Fatal("expected stale bucket to be cleaned after cleanup interval elapses")
	}
}

func TestMetricsAccessToken(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	srv, err := New(handler, Config{
		MetricsAccess:            MetricsAccessConfig{Token: "scrape-secret"},
		RequireMetricsProtection: true,
	})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.RemoteAddr = "198.51.100.10:1234"
	rec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected forbidden without token, got %d", rec.Code)
	}
	resp := decodeAPIError(t, rec.Body.Bytes())
	if resp.Error.Code != "forbidden" {
		t.Fatalf("expected forbidden code, got %q", resp.Error.Code)
	}
	if resp.Error.Message != "metrics access denied" {
		t.Fatalf("expected metrics access message, got %q", resp.Error.Message)
	}

	authedReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	authedReq.RemoteAddr = req.RemoteAddr
	authedReq.Header.Set("Authorization", "Bearer scrape-secret")
	authedRec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(authedRec, authedReq)

	if authedRec.Code != http.StatusOK {
		t.Fatalf("expected success with token, got %d", authedRec.Code)
	}
	if body := authedRec.Body.String(); body == "" {
		t.Fatal("expected metrics body to be returned")
	}
}

func TestMetricsAccessNetworks(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	srv, err := New(handler, Config{
		MetricsAccess:            MetricsAccessConfig{AllowedNetworks: []string{"10.0.0.0/8"}},
		RequireMetricsProtection: true,
	})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	allowedReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	allowedReq.RemoteAddr = "10.1.2.3:9999"
	allowedRec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(allowedRec, allowedReq)

	if allowedRec.Code != http.StatusOK {
		t.Fatalf("expected allowlisted network to succeed, got %d", allowedRec.Code)
	}

	deniedReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	deniedReq.RemoteAddr = "203.0.113.10:9999"
	deniedRec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(deniedRec, deniedReq)

	if deniedRec.Code != http.StatusForbidden {
		t.Fatalf("expected forbidden for non-allowlisted network, got %d", deniedRec.Code)
	}

	healthReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	healthRec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(healthRec, healthReq)

	if healthRec.Code != http.StatusOK {
		t.Fatalf("expected health endpoint to remain public, got %d", healthRec.Code)
	}
}

func TestMetricsAccessRequiredWhenUnconfigured(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	_, err := New(handler, Config{RequireMetricsProtection: true})
	if err == nil {
		t.Fatal("expected error when metrics protection is required")
	}
	if !strings.Contains(err.Error(), "metrics protection required") {
		t.Fatalf("expected metrics protection error, got %v", err)
	}
}

func TestViewerProxyErrorHandlerUsesAPIShape(t *testing.T) {
	t.Parallel()

	handler, _ := newTestHandler(t)
	origin, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatalf("parse viewer origin: %v", err)
	}
	srv, err := New(handler, Config{ViewerOrigin: origin})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/viewer", nil)
	rec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected bad gateway from viewer proxy error, got %d", rec.Code)
	}

	resp := decodeAPIError(t, rec.Body.Bytes())
	if resp.Error.Code != "internal_error" {
		t.Fatalf("expected internal_error code for proxy failure, got %q", resp.Error.Code)
	}
	if resp.Error.Message != "viewer temporarily unavailable" {
		t.Fatalf("expected viewer unavailable message, got %q", resp.Error.Message)
	}
}
