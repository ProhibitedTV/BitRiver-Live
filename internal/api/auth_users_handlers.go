package api

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bitriver-live/internal/auth/oauth"
	"bitriver-live/internal/domain"
)

// Signup performs signup and returns an error when dependent systems reject the operation.
func (h *Handler) Signup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteMethodNotAllowed(w, r, http.MethodPost)
		return
	}

	if !h.AllowSelfSignup {
		WriteRequestError(w, RequestError{Status: http.StatusForbidden, CodeVal: "signup_disabled", Message: "public self-signup is disabled"})
		return
	}

	var req signupRequest
	if !DecodeAndValidate(w, r, &req) {
		return
	}
	if len(req.Password) < 8 {
		WriteRequestError(w, ValidationError("password must be at least 8 characters"))
		return
	}

	user, err := h.authUsersService().CreateUser(domain.UserCreateParams{
		DisplayName: req.DisplayName,
		Email:       req.Email,
		Password:    req.Password,
		SelfSignup:  true,
	})
	if err != nil {
		slog.Error("signup create user failed", "email", req.Email, "error", err)
		WriteRequestError(w, RequestError{Status: http.StatusBadRequest, CodeVal: "signup_failed", Message: "unable to create account", Err: err})
		return
	}

	token, expiresAt, err := h.sessionManager().Create(user.ID)
	if err != nil {
		WriteRequestError(w, err)
		return
	}

	h.setSessionCookie(w, r, token, expiresAt)
	WriteJSON(w, http.StatusCreated, newAuthResponse(user, expiresAt))
}

// Login performs login and returns an error when dependent systems reject the operation.
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteMethodNotAllowed(w, r, http.MethodPost)
		return
	}

	var req loginRequest
	if !DecodeAndValidate(w, r, &req) {
		return
	}

	user, err := h.authUsersService().AuthenticateUser(req.Email, req.Password)
	if err != nil {
		WriteRequestError(w, RequestError{Status: http.StatusUnauthorized, CodeVal: "invalid_credentials", Message: "invalid credentials", Err: err})
		return
	}

	settings, exists, requiresMFA, err := h.mfaRequirement(user)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, err)
		return
	}
	if requiresMFA {
		token, expiresAt, err := h.mfaChallengeManager().Create(user.ID)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, err)
			return
		}
		var enrollment *mfaEnrollmentResponse
		if !exists || !settings.Enabled {
			enrollResp, updated, err := h.prepareMFAEnrollment(user)
			if err != nil {
				WriteError(w, http.StatusInternalServerError, err)
				return
			}
			if _, err := h.authUsersService().UpsertMFASettings(updated); err != nil {
				WriteError(w, http.StatusInternalServerError, err)
				return
			}
			enrollment = &enrollResp
		}
		WriteJSON(w, http.StatusOK, mfaChallengeResponse{
			MFARequired: true,
			MFAToken:    token,
			MFAExpires:  expiresAt.Format(time.RFC3339Nano),
			Enrollment:  enrollment,
		})
		return
	}

	token, expiresAt, err := h.sessionManager().Create(user.ID)
	if err != nil {
		WriteRequestError(w, err)
		return
	}

	h.setSessionCookie(w, r, token, expiresAt)
	WriteJSON(w, http.StatusOK, newAuthResponse(user, expiresAt))
}

type oauthStartRequest struct {
	ReturnTo string `json:"returnTo"`
}

// OAuthProviders performs oauth providers and returns an error when dependent systems reject the operation.
func (h *Handler) OAuthProviders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteMethodNotAllowed(w, r, http.MethodGet)
		return
	}
	providers := []oauth.ProviderInfo{}
	if h.OAuth != nil {
		providers = h.OAuth.Providers()
	}
	WriteJSON(w, http.StatusOK, map[string]any{"providers": providers})
}

// OAuthByProvider performs oauth by provider and returns an error when dependent systems reject the operation.
func (h *Handler) OAuthByProvider(w http.ResponseWriter, r *http.Request) {
	if h.OAuth == nil {
		WriteError(w, http.StatusNotFound, fmt.Errorf("oauth providers not configured"))
		return
	}
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/auth/oauth/")
	parts := strings.Split(strings.Trim(trimmed, "/"), "/")
	if len(parts) < 2 {
		WriteError(w, http.StatusNotFound, fmt.Errorf("invalid oauth path"))
		return
	}
	provider := parts[0]
	action := parts[1]
	switch action {
	case "start":
		h.oauthStart(w, r, provider)
	case "callback":
		h.oauthCallback(w, r, provider)
	default:
		WriteError(w, http.StatusNotFound, fmt.Errorf("invalid oauth action"))
	}
}

const oauthStateCookie = "bitriver_oauth_state"

func (h *Handler) setOAuthState(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	// The provider redirects back with a top-level GET even for strict sessions.
	sameSite := http.SameSiteLaxMode
	if h.sessionCookiePolicy().SameSite == http.SameSiteNoneMode {
		sameSite = http.SameSiteNoneMode
	}
	http.SetCookie(w, &http.Cookie{
		Name: oauthStateCookie, Value: value, Path: "/api/auth/oauth/",
		MaxAge: maxAge, HttpOnly: true, SameSite: sameSite,
		Secure: sameSite == http.SameSiteNoneMode || h.SecureCookie(r),
	})
}

// oauthStart performs oauth start and propagates validation or dependency failures to the caller.
func (h *Handler) oauthStart(w http.ResponseWriter, r *http.Request, provider string) {
	if r.Method != http.MethodPost {
		WriteMethodNotAllowed(w, r, http.MethodPost)
		return
	}
	var req oauthStartRequest
	if !DecodeAndValidate(w, r, &req) {
		return
	}
	begin, err := h.OAuth.Begin(provider, sanitizeReturnPath(req.ReturnTo))
	if errors.Is(err, oauth.ErrProviderNotConfigured) {
		WriteError(w, http.StatusNotFound, fmt.Errorf("oauth provider %s not configured", provider))
		return
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError, err)
		return
	}
	h.setOAuthState(w, r, begin.State, 600)
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]string{"url": begin.URL})
}

// oauthCallback performs oauth callback and propagates validation or dependency failures to the caller.
func (h *Handler) oauthCallback(w http.ResponseWriter, r *http.Request, provider string) {
	if r.Method != http.MethodGet {
		WriteMethodNotAllowed(w, r, http.MethodGet)
		return
	}

	query := r.URL.Query()
	state := query.Get("state")
	cookie, err := r.Cookie(oauthStateCookie)
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		WriteRequestError(w, ValidationError("invalid OAuth state"))
		return
	}
	h.setOAuthState(w, r, "", -1)
	if errParam := query.Get("error"); errParam != "" {
		redirectTarget := "/"
		if dest, err := h.OAuth.Cancel(state); err == nil {
			redirectTarget = dest
		}
		http.Redirect(w, r, appendQueryParam(sanitizeReturnPath(redirectTarget), "oauth", "error"), http.StatusSeeOther)
		return
	}

	code := query.Get("code")
	if strings.TrimSpace(code) == "" {
		WriteRequestError(w, ValidationError("authorization code is required"))
		return
	}

	completion, err := h.OAuth.Complete(provider, state, code)
	returnPath := sanitizeReturnPath(completion.ReturnTo)
	if returnPath == "" {
		returnPath = "/"
	}
	if err != nil {
		if errors.Is(err, oauth.ErrProviderNotConfigured) {
			WriteRequestError(w, RequestError{Status: http.StatusNotFound, Message: fmt.Sprintf("oauth provider %s not configured", provider)})
			return
		}
		http.Redirect(w, r, appendQueryParam(returnPath, "oauth", "error"), http.StatusSeeOther)
		return
	}

	user, err := h.authUsersService().AuthenticateOAuth(domain.OAuthLoginParams{
		Provider:      completion.Profile.Provider,
		Subject:       completion.Profile.Subject,
		Email:         completion.Profile.Email,
		EmailVerified: completion.Profile.EmailVerified,
		DisplayName:   completion.Profile.DisplayName,
	})
	if err != nil {
		http.Redirect(w, r, appendQueryParam(returnPath, "oauth", "error"), http.StatusSeeOther)
		return
	}

	settings, exists, requiresMFA, err := h.mfaRequirement(user)
	if err != nil {
		http.Redirect(w, r, appendQueryParam(returnPath, "oauth", "error"), http.StatusSeeOther)
		return
	}
	if requiresMFA {
		token, _, err := h.mfaChallengeManager().Create(user.ID)
		if err != nil {
			http.Redirect(w, r, appendQueryParam(returnPath, "oauth", "error"), http.StatusSeeOther)
			return
		}
		h.setMFAChallengeCookie(w, r, token)
		requiresEnrollment := !exists || !settings.Enabled
		redirectTarget := buildMFARedirect(returnPath, requiresEnrollment)
		http.Redirect(w, r, redirectTarget, http.StatusSeeOther)
		return
	}

	token, expiresAt, err := h.sessionManager().Create(user.ID)
	if err != nil {
		http.Redirect(w, r, appendQueryParam(returnPath, "oauth", "error"), http.StatusSeeOther)
		return
	}
	h.setSessionCookie(w, r, token, expiresAt)
	http.Redirect(w, r, appendQueryParam(returnPath, "oauth", "success"), http.StatusSeeOther)
}

// sanitizeReturnPath performs sanitize return path and propagates validation or dependency failures to the caller.
func sanitizeReturnPath(input string) string {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "/"
	}
	parsed, err := url.Parse(trimmed)
	if err == nil {
		if parsed.IsAbs() {
			trimmed = parsed.Path
			if parsed.RawQuery != "" {
				trimmed = trimmed + "?" + parsed.RawQuery
			}
		} else {
			trimmed = parsed.RequestURI()
		}
	}
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" || strings.HasPrefix(trimmed, "//") {
		return "/"
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	return trimmed
}

// appendQueryParam performs append query param and propagates validation or dependency failures to the caller.
func appendQueryParam(path, key, value string) string {
	parsed, err := url.Parse(path)
	if err != nil {
		parsed = &url.URL{Path: path}
	}
	if parsed.Scheme != "" && parsed.Host != "" {
		parsed.Scheme = ""
		parsed.Host = ""
	}
	query := parsed.Query()
	query.Set(key, value)
	parsed.RawQuery = query.Encode()
	parsed.Fragment = ""
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.String()
}

// buildMFARedirect builds mfaredirect from runtime state used by downstream handlers.
func buildMFARedirect(returnPath string, enroll bool) string {
	destination := "/signup"
	values := url.Values{}
	if returnPath != "" {
		values.Set("next", returnPath)
	}
	if enroll {
		values.Set("mfa", "enroll")
	} else {
		values.Set("mfa", "verify")
	}
	encoded := values.Encode()
	if encoded == "" {
		return destination
	}
	return destination + "?" + encoded
}

// Session performs session and returns an error when dependent systems reject the operation.
func (h *Handler) Session(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		token := ExtractToken(r)
		if token == "" {
			WriteError(w, http.StatusUnauthorized, fmt.Errorf("missing session token"))
			return
		}
		userID, expiresAt, ok, err := h.sessionManager().Validate(token)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, err)
			return
		}
		if !ok {
			WriteError(w, http.StatusUnauthorized, fmt.Errorf("invalid or expired session"))
			return
		}
		user, exists := h.authUsersService().GetUser(userID)
		if !exists {
			WriteError(w, http.StatusUnauthorized, fmt.Errorf("account not found"))
			return
		}
		if _, err := r.Cookie("bitriver_session"); err == nil {
			h.RefreshSessionCookie(w, r, token, expiresAt)
		}
		WriteJSON(w, http.StatusOK, newAuthResponse(user, expiresAt))
	case http.MethodDelete:
		token := ExtractToken(r)
		if token == "" {
			WriteError(w, http.StatusBadRequest, fmt.Errorf("missing session token"))
			return
		}
		if err := h.sessionManager().Revoke(token); err != nil {
			WriteError(w, http.StatusInternalServerError, err)
			return
		}
		h.ClearSessionCookie(w, r)
		w.WriteHeader(http.StatusNoContent)
	default:
		WriteMethodNotAllowed(w, r, http.MethodGet, http.MethodDelete)
	}
}

// ExtractToken performs extract token and returns an error when dependent systems reject the operation.
func ExtractToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if header != "" {
		parts := strings.SplitN(header, " ", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			return strings.TrimSpace(parts[1])
		}
	}
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		return cookie.Value
	}
	return ""
}

// Users

type createUserRequest struct {
	DisplayName string   `json:"displayName"`
	Email       string   `json:"email"`
	Roles       []string `json:"roles"`
	Password    string   `json:"password,omitempty"`
}

type updateUserRequest struct {
	DisplayName *string   `json:"displayName"`
	Email       *string   `json:"email"`
	Roles       *[]string `json:"roles"`
}

type signupRequest struct {
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	Password    string `json:"password"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type authResponse struct {
	ExpiresAt string       `json:"expiresAt"`
	User      userResponse `json:"user"`
}

type viewerAuthResponse struct {
	AllowSelfSignup bool          `json:"allowSelfSignup"`
	LogoutURL       string        `json:"logoutUrl,omitempty"`
	User            *userResponse `json:"user,omitempty"`
}

type userResponse struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"displayName"`
	Email       string   `json:"email"`
	Roles       []string `json:"roles"`
	SelfSignup  bool     `json:"selfSignup"`
	HasPassword bool     `json:"hasPassword"`
	CreatedAt   string   `json:"createdAt"`
}

// newUserResponse builds and returns user response using the supplied dependencies.
func newUserResponse(user domain.User) userResponse {
	return userResponse{
		ID:          user.ID,
		DisplayName: user.DisplayName,
		Email:       user.Email,
		Roles:       append([]string{}, user.Roles...),
		SelfSignup:  user.SelfSignup,
		HasPassword: user.PasswordHash != "",
		CreatedAt:   user.CreatedAt.Format(time.RFC3339Nano),
	}
}

// newAuthResponse builds and returns auth response using the supplied dependencies.
func newAuthResponse(user domain.User, expires time.Time) authResponse {
	return authResponse{
		ExpiresAt: expires.UTC().Format(time.RFC3339Nano),
		User:      newUserResponse(user),
	}
}

// ViewerMe returns viewer auth/session state without treating anonymous viewers
// as hard failures so the viewer shell can render auth affordances in place.
func (h *Handler) ViewerMe(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		response := viewerAuthResponse{
			AllowSelfSignup: h.AllowSelfSignup,
			LogoutURL:       "/api/viewer/me",
		}
		if user, ok := UserFromContext(r.Context()); ok {
			payload := newUserResponse(user)
			response.User = &payload
		}
		WriteJSON(w, http.StatusOK, response)
	case http.MethodDelete:
		token := ExtractToken(r)
		if err := h.sessionManager().Revoke(token); err != nil {
			WriteError(w, http.StatusInternalServerError, err)
			return
		}
		h.clearMFAChallengeCookie(w, r)
		h.ClearSessionCookie(w, r)
		w.WriteHeader(http.StatusNoContent)
	default:
		WriteMethodNotAllowed(w, r, http.MethodGet, http.MethodDelete)
	}
}

// Users performs users and returns an error when dependent systems reject the operation.
func (h *Handler) Users(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if _, ok := h.requireRole(w, r, roleAdmin); !ok {
			return
		}
		users := h.authUsersService().ListUsers()
		response := make([]userResponse, 0, len(users))
		for _, user := range users {
			response = append(response, newUserResponse(user))
		}
		WriteJSON(w, http.StatusOK, response)
	case http.MethodPost:
		if _, ok := h.requireRole(w, r, roleAdmin); !ok {
			return
		}
		var req createUserRequest
		if !DecodeAndValidate(w, r, &req) {
			return
		}
		user, err := h.authUsersService().CreateUser(domain.UserCreateParams{
			DisplayName: req.DisplayName,
			Email:       req.Email,
			Roles:       req.Roles,
			Password:    req.Password,
		})
		if err != nil {
			WriteError(w, http.StatusBadRequest, err)
			return
		}
		WriteJSON(w, http.StatusCreated, newUserResponse(user))
	default:
		WriteMethodNotAllowed(w, r, http.MethodGet, http.MethodPost)
	}
}

// UserByID performs user by id and returns an error when dependent systems reject the operation.
func (h *Handler) UserByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/users/")
	if id == "" {
		WriteError(w, http.StatusNotFound, fmt.Errorf("user id missing"))
		return
	}

	switch r.Method {
	case http.MethodGet:
		requester, ok := h.requireAuthenticatedUser(w, r)
		if !ok {
			return
		}
		if requester.ID != id && !requester.HasRole(roleAdmin) {
			WriteError(w, http.StatusForbidden, fmt.Errorf("forbidden"))
			return
		}
		user, ok := h.authUsersService().GetUser(id)
		if !ok {
			WriteError(w, http.StatusNotFound, fmt.Errorf("user %s not found", id))
			return
		}
		WriteJSON(w, http.StatusOK, newUserResponse(user))
	case http.MethodPatch:
		if _, ok := h.requireRole(w, r, roleAdmin); !ok {
			return
		}
		var req updateUserRequest
		if !DecodeAndValidate(w, r, &req) {
			return
		}
		update := domain.UserUpdate{}
		if req.DisplayName != nil {
			update.DisplayName = req.DisplayName
		}
		if req.Email != nil {
			update.Email = req.Email
		}
		if req.Roles != nil {
			rolesCopy := append([]string{}, (*req.Roles)...)
			update.Roles = &rolesCopy
		}
		user, err := h.authUsersService().UpdateUser(id, update)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err)
			return
		}
		WriteJSON(w, http.StatusOK, newUserResponse(user))
	case http.MethodDelete:
		if _, ok := h.requireRole(w, r, roleAdmin); !ok {
			return
		}
		if err := h.authUsersService().DeleteUser(id); err != nil {
			WriteError(w, http.StatusBadRequest, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		WriteMethodNotAllowed(w, r, http.MethodGet, http.MethodPatch, http.MethodDelete)
	}
}
