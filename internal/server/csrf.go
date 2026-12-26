package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"bitriver-live/internal/api"
)

const (
	csrfCookieName  = "bitriver_csrf"
	csrfHeaderName  = "X-CSRF-Token"
	csrfTokenLength = 32
)

// csrfExemptPaths is the explicit allowlist of machine-to-machine endpoints
// that are protected by independent shared-secret signatures/tokens.
var csrfExemptPaths = []string{
	"/api/ingest/srs-hook",
	"/api/ingest/srs/",
	"/api/payments/webhooks/",
}

var csrfTokenGenerator = generateCSRFToken

func csrfMiddleware(handler *api.Handler, logger *slog.Logger, resolver *clientIPResolver, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, authenticated := api.UserFromContext(r.Context())
		inspect := authenticated && csrfShouldInspect(r) && cookieAuthWithoutBearer(r) && !csrfPathExempt(r.URL.Path)
		// Bootstrap first-party clients at sign-in, including challenge responses,
		// and let existing sessions obtain their token on a safe read.
		seed := r.URL.Path == "/api/auth/login" || r.URL.Path == "/api/auth/signup" || r.URL.Path == "/api/auth/mfa/verify" ||
			(r.Method == http.MethodGet && authenticated && cookieAuthWithoutBearer(r))
		if !inspect && !seed {
			next.ServeHTTP(w, r)
			return
		}

		csrfCookie, err := r.Cookie(csrfCookieName)
		if err != nil || strings.TrimSpace(csrfCookie.Value) == "" {
			csrfCookie, err = setCSRFCookie(w, r, handler)
			if err != nil {
				if requestLogger := loggingWithRequest(logger, resolver, r); requestLogger != nil {
					requestLogger.Warn("csrf token creation failed", "path", r.URL.Path, "err", err)
				}
				api.WriteError(w, http.StatusForbidden, fmt.Errorf("csrf token creation failed"))
				return
			}
		}

		w.Header().Set(csrfHeaderName, csrfCookie.Value)
		w.Header().Set("Cache-Control", "private, no-store")
		if !inspect {
			next.ServeHTTP(w, r)
			return
		}
		provided := strings.TrimSpace(r.Header.Get(csrfHeaderName))
		if subtle.ConstantTimeCompare([]byte(provided), []byte(csrfCookie.Value)) != 1 {
			if requestLogger := loggingWithRequest(logger, resolver, r); requestLogger != nil {
				requestLogger.Warn("csrf token validation failed", "path", r.URL.Path)
			}
			api.WriteError(w, http.StatusForbidden, fmt.Errorf("invalid csrf token"))
			return
		}

		next.ServeHTTP(w, r)
	})
}

func csrfShouldInspect(r *http.Request) bool {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func csrfPathExempt(path string) bool {
	for _, exempt := range csrfExemptPaths {
		if strings.HasSuffix(exempt, "/") {
			if strings.HasPrefix(path, exempt) {
				return true
			}
			continue
		}
		if path == exempt {
			return true
		}
	}
	return false
}

func cookieAuthWithoutBearer(r *http.Request) bool {
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
		return false
	}
	cookie, err := r.Cookie("bitriver_session")
	if err != nil {
		return false
	}
	return strings.TrimSpace(cookie.Value) != ""
}

func setCSRFCookie(w http.ResponseWriter, r *http.Request, h *api.Handler) (*http.Cookie, error) {
	token, err := csrfTokenGenerator()
	if err != nil {
		return nil, err
	}
	cookie := &http.Cookie{
		Name:     csrfCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: false,
		Secure:   h.SecureCookie(r),
		SameSite: h.SessionCookiePolicy.SameSite,
	}
	http.SetCookie(w, cookie)
	return cookie, nil
}

func generateCSRFToken() (string, error) {
	buf := make([]byte, csrfTokenLength)
	if _, err := rand.Read(buf); err != nil {
		return "", errors.New("generate csrf token")
	}
	return hex.EncodeToString(buf), nil
}
