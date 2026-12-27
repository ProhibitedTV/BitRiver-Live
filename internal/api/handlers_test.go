package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"bitriver-live/internal/auth"
	"bitriver-live/internal/auth/oauth"
	"bitriver-live/internal/chat"
	"bitriver-live/internal/domain"
	"bitriver-live/internal/ingest"
	"bitriver-live/internal/observability/metrics"
	"bitriver-live/internal/service"
	"bitriver-live/internal/storage"
)

type testErrorResponse struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeAPIError(t *testing.T, body []byte) testErrorResponse {
	t.Helper()
	var resp testErrorResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return resp
}

type countingChannelsService struct {
	service.ChannelsDirectoryUseCase
	mu                  sync.Mutex
	countFollowersCalls map[string]int
	listUsersCalls      int
	listProfilesCalls   int
	getUserCalls        int
	getProfileCalls     int
}

func newCountingChannelsService(base service.ChannelsDirectoryUseCase) *countingChannelsService {
	return &countingChannelsService{ChannelsDirectoryUseCase: base, countFollowersCalls: map[string]int{}}
}

func (s *countingChannelsService) ListUsers() []domain.User {
	s.mu.Lock()
	s.listUsersCalls++
	s.mu.Unlock()
	return s.ChannelsDirectoryUseCase.ListUsers()
}

func (s *countingChannelsService) ListProfiles() []domain.Profile {
	s.mu.Lock()
	s.listProfilesCalls++
	s.mu.Unlock()
	return s.ChannelsDirectoryUseCase.ListProfiles()
}

func (s *countingChannelsService) GetUser(id string) (domain.User, bool) {
	s.mu.Lock()
	s.getUserCalls++
	s.mu.Unlock()
	return s.ChannelsDirectoryUseCase.GetUser(id)
}

func (s *countingChannelsService) GetProfile(userID string) (domain.Profile, bool) {
	s.mu.Lock()
	s.getProfileCalls++
	s.mu.Unlock()
	return s.ChannelsDirectoryUseCase.GetProfile(userID)
}

func (s *countingChannelsService) ListUsersCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listUsersCalls
}

func (s *countingChannelsService) ListProfilesCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listProfilesCalls
}

func (s *countingChannelsService) GetUserCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getUserCalls
}

func (s *countingChannelsService) GetProfileCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getProfileCalls
}
func (s *countingChannelsService) CountFollowers(channelID string) int {
	s.mu.Lock()
	s.countFollowersCalls[channelID]++
	s.mu.Unlock()
	return s.ChannelsDirectoryUseCase.CountFollowers(channelID)
}

func (s *countingChannelsService) CallsFor(channelID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.countFollowersCalls[channelID]
}

func newTestHandler(t *testing.T) (*Handler, *storage.Storage) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "store.json")
	store, err := storage.NewStorage(path)
	if err != nil {
		t.Fatalf("NewStorage error: %v", err)
	}
	sessions := auth.NewSessionManager(24 * time.Hour)
	useCases := service.NewStoreUseCases(store)
	return NewHandler(Dependencies{Sessions: sessions, AuthUsersService: useCases, ChannelsService: useCases, UploadsService: useCases, RecordingsService: useCases, ChatModerationService: useCases, LegalService: service.NewLegalService(store), StreamsService: useCases, ProfilesService: useCases, AnalyticsService: useCases, SystemService: useCases, MonetizationService: useCases, PaymentService: service.NewPaymentService(store, nil)}), store
}

type ingestUnavailableRepo struct {
	storage.Repository
}

type pingFunc func(context.Context) error

func (f pingFunc) Ping(ctx context.Context) error {
	return f(ctx)
}

type failingRepository struct {
	storage.Repository
	err error
}

func (r failingRepository) Ping(context.Context) error {
	return r.err
}

type ingestHealthRepository struct {
	storage.Repository
	health []ingest.HealthStatus
}

func (r ingestHealthRepository) IngestHealth(context.Context) []ingest.HealthStatus {
	return r.health
}

func (r ingestHealthRepository) LastIngestHealth() ([]ingest.HealthStatus, time.Time) {
	return r.health, time.Now()
}

type trackingIngestHealthRepository struct {
	storage.Repository
	cached    []ingest.HealthStatus
	live      []ingest.HealthStatus
	cachedAt  time.Time
	liveCalls int
}

func (r *trackingIngestHealthRepository) IngestHealth(context.Context) []ingest.HealthStatus {
	r.liveCalls++
	return append([]ingest.HealthStatus(nil), r.live...)
}

func (r *trackingIngestHealthRepository) LastIngestHealth() ([]ingest.HealthStatus, time.Time) {
	return append([]ingest.HealthStatus(nil), r.cached...), r.cachedAt
}

func (r ingestUnavailableRepo) StartStream(channelID string, renditions []string) (domain.StreamSession, error) {
	return domain.StreamSession{}, storage.ErrIngestControllerUnavailable
}

func (r ingestUnavailableRepo) StopStream(channelID string, peakConcurrent int) (domain.StreamSession, error) {
	return domain.StreamSession{}, storage.ErrIngestControllerUnavailable
}

func withUser(req *http.Request, user domain.User) *http.Request {
	return req.WithContext(ContextWithUser(req.Context(), user))
}

type oauthStub struct {
	providers      []oauth.ProviderInfo
	beginResult    oauth.BeginResult
	beginError     error
	completeResult oauth.Completion
	completeError  error
	cancelResult   string
	cancelError    error
	lastBegin      struct {
		provider string
		returnTo string
	}
	lastComplete struct {
		provider string
		state    string
		code     string
	}
	lastCancel string
}

type profileRepositoryWithOrphan struct {
	storage.Repository
	orphan domain.Profile
}

func (r profileRepositoryWithOrphan) ListProfiles() []domain.Profile {
	profiles := r.Repository.ListProfiles()
	return append(profiles, r.orphan)
}

func (s *oauthStub) Providers() []oauth.ProviderInfo {
	if s.providers != nil {
		return s.providers
	}
	return []oauth.ProviderInfo{}
}

func (s *oauthStub) Begin(provider, returnTo string) (oauth.BeginResult, error) {
	s.lastBegin.provider = provider
	s.lastBegin.returnTo = returnTo
	if s.beginError != nil {
		return oauth.BeginResult{}, s.beginError
	}
	return s.beginResult, nil
}

func (s *oauthStub) Complete(provider, state, code string) (oauth.Completion, error) {
	s.lastComplete.provider = provider
	s.lastComplete.state = state
	s.lastComplete.code = code
	if s.completeError != nil {
		return oauth.Completion{}, s.completeError
	}
	return s.completeResult, nil
}

func (s *oauthStub) Cancel(state string) (string, error) {
	s.lastCancel = state
	if s.cancelError != nil {
		return "", s.cancelError
	}
	return s.cancelResult, nil
}

func TestProfilesList(t *testing.T) {
	handler, store := newTestHandler(t)

	viewer, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer", Email: "viewer@example.com"})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}

	creatorOne, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator One", Email: "creator1@example.com"})
	if err != nil {
		t.Fatalf("CreateUser creatorOne: %v", err)
	}
	creatorTwo, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator Two", Email: "creator2@example.com"})
	if err != nil {
		t.Fatalf("CreateUser creatorTwo: %v", err)
	}

	channel, err := store.CreateChannel(creatorOne.ID, "Channel One", "Gaming", []string{"play"})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	featured := channel.ID
	topFriends := []string{creatorTwo.ID}
	bioOne := "Streaming adventures"
	avatarOne := "https://example.com/avatar.png"
	bannerOne := "https://example.com/banner.png"
	if _, err := store.UpsertProfile(creatorOne.ID, storage.ProfileUpdate{
		Bio:               &bioOne,
		AvatarURL:         &avatarOne,
		BannerURL:         &bannerOne,
		FeaturedChannelID: &featured,
		TopFriends:        &topFriends,
	}); err != nil {
		t.Fatalf("UpsertProfile creatorOne: %v", err)
	}

	bioTwo := "Chill streams"
	if _, err := store.UpsertProfile(creatorTwo.ID, storage.ProfileUpdate{Bio: &bioTwo}); err != nil {
		t.Fatalf("UpsertProfile creatorTwo: %v", err)
	}

	orphan := domain.Profile{
		UserID:    "missing-user",
		Bio:       "ghost profile",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	handler.ProfilesService = profileRepositoryWithOrphan{Repository: store, orphan: orphan}

	assertProfilesResponse := func(body []byte) map[string]profileViewResponse {
		var payload []profileViewResponse
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}

		if len(payload) != 2 {
			t.Fatalf("expected 2 profiles because orphaned entries should be omitted, got %d", len(payload))
		}

		profilesByUser := make(map[string]profileViewResponse)
		for _, p := range payload {
			profilesByUser[p.UserID] = p
		}

		profileOne, ok := profilesByUser[creatorOne.ID]
		if !ok {
			t.Fatalf("missing profile for %s", creatorOne.ID)
		}
		if profileOne.DisplayName != creatorOne.DisplayName {
			t.Fatalf("expected display name %q, got %q", creatorOne.DisplayName, profileOne.DisplayName)
		}
		if profileOne.FeaturedChannelID == nil || *profileOne.FeaturedChannelID != channel.ID {
			t.Fatalf("expected featured channel %s, got %v", channel.ID, profileOne.FeaturedChannelID)
		}
		if len(profileOne.TopFriends) != 1 || profileOne.TopFriends[0].UserID != creatorTwo.ID {
			t.Fatalf("expected top friend %s, got %+v", creatorTwo.ID, profileOne.TopFriends)
		}
		if len(profileOne.Channels) != 1 || profileOne.Channels[0].ID != channel.ID {
			t.Fatalf("expected channel %s, got %+v", channel.ID, profileOne.Channels)
		}

		profileTwo, ok := profilesByUser[creatorTwo.ID]
		if !ok {
			t.Fatalf("missing profile for %s", creatorTwo.ID)
		}
		if profileTwo.FeaturedChannelID != nil {
			t.Fatalf("expected no featured channel for %s", creatorTwo.ID)
		}

		return profilesByUser
	}

	req := httptest.NewRequest(http.MethodGet, "/api/profiles", nil)
	req = withUser(req, viewer)
	rec := httptest.NewRecorder()
	handler.Profiles(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	profilesAuthenticated := assertProfilesResponse(rec.Body.Bytes())

	unauthReq := httptest.NewRequest(http.MethodGet, "/api/profiles", nil)
	unauthRec := httptest.NewRecorder()
	handler.Profiles(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for unauthenticated request, got %d", unauthRec.Code)
	}

	profilesPublic := assertProfilesResponse(unauthRec.Body.Bytes())
	if !reflect.DeepEqual(profilesAuthenticated, profilesPublic) {
		t.Fatalf("expected public and authenticated profile responses to match")
	}
}

func TestUsersEndpointCreatesAndListsUsers(t *testing.T) {
	handler, store := newTestHandler(t)

	admin, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Admin",
		Email:       "admin@example.com",
		Roles:       []string{"admin"},
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}

	payload := map[string]interface{}{
		"displayName": "Alice",
		"email":       "alice@example.com",
		"roles":       []string{"creator"},
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/users", bytes.NewReader(body))
	req = withUser(req, admin)
	rec := httptest.NewRecorder()

	handler.Users(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/users", nil)
	req = withUser(req, admin)
	rec = httptest.NewRecorder()
	handler.Users(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var response []userResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(response) < 2 {
		t.Fatalf("expected at least 2 users, got %d", len(response))
	}
	found := false
	for _, u := range response {
		if u.Email == "alice@example.com" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected to find alice@example.com in response")
	}
}

func TestAuthorizationEnforced(t *testing.T) {
	handler, store := newTestHandler(t)

	payload := map[string]interface{}{
		"displayName": "Bob",
		"email":       "bob@example.com",
		"roles":       []string{"creator"},
	}
	body, _ := json.Marshal(payload)

	// Anonymous request should be rejected with 401.
	req := httptest.NewRequest(http.MethodPost, "/api/users", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.Users(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401 for anonymous request, got %d", rec.Code)
	}

	viewer, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/users", bytes.NewReader(body))
	req = withUser(req, viewer)
	rec = httptest.NewRecorder()
	handler.Users(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status 403 for viewer, got %d", rec.Code)
	}

	admin, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Admin",
		Email:       "admin@example.com",
		Roles:       []string{"admin"},
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/users", bytes.NewReader(body))
	req = withUser(req, admin)
	rec = httptest.NewRecorder()
	handler.Users(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status 201 for admin, got %d", rec.Code)
	}
}

func TestUserByID(t *testing.T) {
	updatedName := "Updated Creator"
	updatedRoles := []string{"creator", "moderator"}

	cases := []struct {
		name       string
		method     string
		setup      func(t *testing.T, store *storage.Storage) (requester domain.User, target domain.User, body []byte)
		wantStatus int
		assert     func(t *testing.T, rec *httptest.ResponseRecorder, store *storage.Storage, target domain.User)
	}{
		{
			name:   "owner gets own record",
			method: http.MethodGet,
			setup: func(t *testing.T, store *storage.Storage) (domain.User, domain.User, []byte) {
				owner, err := store.CreateUser(storage.CreateUserParams{
					DisplayName: "Owner",
					Email:       "owner@example.com",
					Roles:       []string{"creator"},
				})
				if err != nil {
					t.Fatalf("CreateUser owner: %v", err)
				}
				return owner, owner, nil
			},
			wantStatus: http.StatusOK,
			assert: func(t *testing.T, rec *httptest.ResponseRecorder, store *storage.Storage, target domain.User) {
				var resp userResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatalf("decode response: %v", err)
				}
				if resp.ID != target.ID {
					t.Fatalf("expected id %s, got %s", target.ID, resp.ID)
				}
				if resp.DisplayName != target.DisplayName {
					t.Fatalf("expected display name %q, got %q", target.DisplayName, resp.DisplayName)
				}
				if resp.Email != target.Email {
					t.Fatalf("expected email %q, got %q", target.Email, resp.Email)
				}
				if !reflect.DeepEqual(resp.Roles, target.Roles) {
					t.Fatalf("expected roles %v, got %v", target.Roles, resp.Roles)
				}

				persisted, ok := store.GetUser(target.ID)
				if !ok {
					t.Fatalf("expected user %s to exist", target.ID)
				}
				if persisted.Email != target.Email {
					t.Fatalf("expected persisted email %q, got %q", target.Email, persisted.Email)
				}
				if !reflect.DeepEqual(persisted.Roles, target.Roles) {
					t.Fatalf("expected persisted roles %v, got %v", target.Roles, persisted.Roles)
				}
			},
		},
		{
			name:   "non-admin forbidden from viewing others",
			method: http.MethodGet,
			setup: func(t *testing.T, store *storage.Storage) (domain.User, domain.User, []byte) {
				viewer, err := store.CreateUser(storage.CreateUserParams{
					DisplayName: "Viewer",
					Email:       "viewer@example.com",
				})
				if err != nil {
					t.Fatalf("CreateUser viewer: %v", err)
				}
				creator, err := store.CreateUser(storage.CreateUserParams{
					DisplayName: "Creator",
					Email:       "creator@example.com",
					Roles:       []string{"creator"},
				})
				if err != nil {
					t.Fatalf("CreateUser creator: %v", err)
				}
				return viewer, creator, nil
			},
			wantStatus: http.StatusForbidden,
			assert: func(t *testing.T, rec *httptest.ResponseRecorder, store *storage.Storage, target domain.User) {
				resp := decodeAPIError(t, rec.Body.Bytes())
				if resp.Error.Message == "" {
					t.Fatal("expected error message in response")
				}
				if _, ok := store.GetUser(target.ID); !ok {
					t.Fatalf("expected user %s to remain in store", target.ID)
				}
			},
		},
		{
			name:   "admin patches another user",
			method: http.MethodPatch,
			setup: func(t *testing.T, store *storage.Storage) (domain.User, domain.User, []byte) {
				admin, err := store.CreateUser(storage.CreateUserParams{
					DisplayName: "Admin",
					Email:       "admin@example.com",
					Roles:       []string{"admin"},
				})
				if err != nil {
					t.Fatalf("CreateUser admin: %v", err)
				}
				target, err := store.CreateUser(storage.CreateUserParams{
					DisplayName: "Original Creator",
					Email:       "creator2@example.com",
					Roles:       []string{"creator"},
				})
				if err != nil {
					t.Fatalf("CreateUser target: %v", err)
				}
				payload := map[string]interface{}{
					"displayName": updatedName,
					"roles":       updatedRoles,
				}
				body, err := json.Marshal(payload)
				if err != nil {
					t.Fatalf("marshal payload: %v", err)
				}
				return admin, target, body
			},
			wantStatus: http.StatusOK,
			assert: func(t *testing.T, rec *httptest.ResponseRecorder, store *storage.Storage, target domain.User) {
				var resp userResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatalf("decode response: %v", err)
				}
				if resp.ID != target.ID {
					t.Fatalf("expected id %s, got %s", target.ID, resp.ID)
				}
				if resp.DisplayName != updatedName {
					t.Fatalf("expected display name %q, got %q", updatedName, resp.DisplayName)
				}
				if !reflect.DeepEqual(resp.Roles, updatedRoles) {
					t.Fatalf("expected roles %v, got %v", updatedRoles, resp.Roles)
				}
				persisted, ok := store.GetUser(target.ID)
				if !ok {
					t.Fatalf("expected user %s to exist", target.ID)
				}
				if persisted.DisplayName != updatedName {
					t.Fatalf("expected persisted display name %q, got %q", updatedName, persisted.DisplayName)
				}
				if !reflect.DeepEqual(persisted.Roles, updatedRoles) {
					t.Fatalf("expected persisted roles %v, got %v", updatedRoles, persisted.Roles)
				}
			},
		},
		{
			name:   "admin deletes user",
			method: http.MethodDelete,
			setup: func(t *testing.T, store *storage.Storage) (domain.User, domain.User, []byte) {
				admin, err := store.CreateUser(storage.CreateUserParams{
					DisplayName: "Admin",
					Email:       "delete-admin@example.com",
					Roles:       []string{"admin"},
				})
				if err != nil {
					t.Fatalf("CreateUser admin: %v", err)
				}
				target, err := store.CreateUser(storage.CreateUserParams{
					DisplayName: "Deletable",
					Email:       "delete-me@example.com",
				})
				if err != nil {
					t.Fatalf("CreateUser target: %v", err)
				}
				return admin, target, nil
			},
			wantStatus: http.StatusNoContent,
			assert: func(t *testing.T, rec *httptest.ResponseRecorder, store *storage.Storage, target domain.User) {
				if body := strings.TrimSpace(rec.Body.String()); body != "" {
					t.Fatalf("expected empty body, got %q", body)
				}
				if _, ok := store.GetUser(target.ID); ok {
					t.Fatalf("expected user %s to be deleted", target.ID)
				}
				if err := store.DeleteUser(target.ID); err == nil {
					t.Fatalf("expected deleting removed user to error")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, store := newTestHandler(t)
			requester, target, body := tc.setup(t, store)

			var reader io.Reader
			if body != nil {
				reader = bytes.NewReader(body)
			}
			req := httptest.NewRequest(tc.method, "/api/users/"+target.ID, reader)
			if requester.ID != "" {
				req = withUser(req, requester)
			}

			rec := httptest.NewRecorder()
			handler.UserByID(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("expected status %d, got %d", tc.wantStatus, rec.Code)
			}

			tc.assert(t, rec, store, target)
		})
	}
}

func TestSignupAndLoginFlow(t *testing.T) {
	handler, _ := newTestHandler(t)

	signupPayload := map[string]string{
		"displayName": "Viewer",
		"email":       "viewer@example.com",
		"password":    "supersecret",
	}
	body, _ := json.Marshal(signupPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/signup", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.Signup(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected signup status 201, got %d", rec.Code)
	}

	var signed authResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &signed); err != nil {
		t.Fatalf("decode signup response: %v", err)
	}
	if signed.ExpiresAt == "" {
		t.Fatal("expected signup response to include expiry")
	}
	if !signed.User.SelfSignup {
		t.Fatal("expected user to be marked as self-signup")
	}

	signupCookie := findCookie(t, rec.Result().Cookies(), "bitriver_session")
	if signupCookie.Value == "" {
		t.Fatal("expected signup to set session cookie")
	}
	if !signupCookie.HttpOnly {
		t.Fatal("expected session cookie to be HttpOnly")
	}
	if signupCookie.Secure {
		t.Fatal("expected HTTP signup to issue non-secure cookie")
	}
	if signupCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected SameSite=Strict, got %v", signupCookie.SameSite)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/auth/session", nil)
	req.AddCookie(signupCookie)
	rec = httptest.NewRecorder()
	handler.Session(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected session status 200, got %d", rec.Code)
	}

	loginPayload := map[string]string{
		"email":    "viewer@example.com",
		"password": "supersecret",
	}
	body, _ = json.Marshal(loginPayload)
	req = httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	handler.Login(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected login status 200, got %d", rec.Code)
	}

	var loggedIn authResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &loggedIn); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if loggedIn.ExpiresAt == "" {
		t.Fatal("expected login response to include expiry")
	}

	loginCookie := findCookie(t, rec.Result().Cookies(), "bitriver_session")
	if loginCookie.Value == "" {
		t.Fatal("expected login to refresh session cookie")
	}
	if loginCookie.Value == signupCookie.Value {
		t.Fatal("expected login to issue a new session token")
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/auth/session", nil)
	req.AddCookie(loginCookie)
	rec = httptest.NewRecorder()
	handler.Session(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected delete session status 204, got %d", rec.Code)
	}

	clearedCookie := findCookie(t, rec.Result().Cookies(), "bitriver_session")
	if clearedCookie.Value != "" {
		t.Fatal("expected logout cookie to be cleared")
	}
	if clearedCookie.MaxAge != -1 {
		t.Fatalf("expected cleared cookie to have MaxAge=-1, got %d", clearedCookie.MaxAge)
	}
	if clearedCookie.Secure {
		t.Fatal("expected HTTP logout to issue non-secure cookie")
	}

	if _, _, ok, err := handler.sessionManager().Validate(loginCookie.Value); err != nil || ok {
		if err != nil {
			t.Fatalf("Validate returned error: %v", err)
		}
		t.Fatal("expected logout to revoke session token")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/auth/session", nil)
	req.AddCookie(loginCookie)
	rec = httptest.NewRecorder()
	handler.Session(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected session to be revoked, got status %d", rec.Code)
	}
}

func TestSessionCookiePolicyCrossSite(t *testing.T) {
	handler, _ := newTestHandler(t)
	handler.SessionCookiePolicy = SessionCookiePolicy{
		SameSite:   http.SameSiteNoneMode,
		SecureMode: SessionCookieSecureAlways,
	}

	signupPayload := map[string]string{
		"displayName": "Viewer",
		"email":       "viewer@example.com",
		"password":    "supersecret",
	}
	body, _ := json.Marshal(signupPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/signup", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.Signup(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected signup status 201, got %d", rec.Code)
	}

	signupCookie := findCookie(t, rec.Result().Cookies(), "bitriver_session")
	if signupCookie.SameSite != http.SameSiteNoneMode {
		t.Fatalf("expected SameSite=None, got %v", signupCookie.SameSite)
	}
	if !signupCookie.Secure {
		t.Fatal("expected cross-site policy to enforce Secure on session cookie")
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/auth/session", nil)
	req.AddCookie(signupCookie)
	rec = httptest.NewRecorder()
	handler.Session(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected delete session status 204, got %d", rec.Code)
	}

	clearedCookie := findCookie(t, rec.Result().Cookies(), "bitriver_session")
	if clearedCookie.SameSite != http.SameSiteNoneMode {
		t.Fatalf("expected cleared cookie to retain SameSite=None, got %v", clearedCookie.SameSite)
	}
	if !clearedCookie.Secure {
		t.Fatal("expected cross-site cleared cookie to enforce Secure")
	}
}

func TestSignupRejectsShortPassword(t *testing.T) {
	handler, store := newTestHandler(t)

	signupPayload := map[string]string{
		"displayName": "Viewer",
		"email":       "viewer@example.com",
		"password":    "shortpw",
	}
	body, _ := json.Marshal(signupPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/signup", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.Signup(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected signup status 400, got %d", rec.Code)
	}

	resp := decodeAPIError(t, rec.Body.Bytes())
	if resp.Error.Message != "password must be at least 8 characters" {
		t.Fatalf("unexpected error message: %q", resp.Error.Message)
	}

	if _, ok := store.FindUserByEmail("viewer@example.com"); ok {
		t.Fatal("unexpected user created for short password")
	}

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "bitriver_session" {
			t.Fatal("unexpected session cookie issued for short password")
		}
	}
}

func TestSignupHidesDuplicateEmailDetails(t *testing.T) {
	handler, store := newTestHandler(t)

	_, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Existing",
		Email:       "viewer@example.com",
		Password:    "supersafe",
		SelfSignup:  true,
	})
	if err != nil {
		t.Fatalf("seed existing user: %v", err)
	}

	signupPayload := map[string]string{
		"displayName": "Viewer",
		"email":       "viewer@example.com",
		"password":    "anothersecret",
	}
	body, _ := json.Marshal(signupPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/signup", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.Signup(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected signup status 400, got %d", rec.Code)
	}

	resp := decodeAPIError(t, rec.Body.Bytes())
	if resp.Error.Message != "unable to create account" {
		t.Fatalf("unexpected error message: %q", resp.Error.Message)
	}

	if _, ok := store.FindUserByEmail("viewer@example.com"); !ok {
		t.Fatal("existing account should remain after duplicate signup")
	}
}

func TestSignupDisabled(t *testing.T) {
	handler, _ := newTestHandler(t)
	handler.AllowSelfSignup = false

	signupPayload := map[string]string{
		"displayName": "Viewer",
		"email":       "viewer@example.com",
		"password":    "supersecret",
	}
	body, _ := json.Marshal(signupPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/signup", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.Signup(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status 403 when self-signup disabled, got %d", rec.Code)
	}

	resp := decodeAPIError(t, rec.Body.Bytes())
	if resp.Error.Message == "" {
		t.Fatal("expected error message in response")
	}
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "bitriver_session" {
			t.Fatal("unexpected session cookie issued when signup disabled")
		}
	}
}

func TestDirectoryFiltersChannelsByQuery(t *testing.T) {
	handler, store := newTestHandler(t)

	creatorOne, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Coder One", Email: "coder1@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create first creator: %v", err)
	}
	creatorTwo, err := store.CreateUser(storage.CreateUserParams{DisplayName: "RetroMaster", Email: "retro@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create second creator: %v", err)
	}
	creatorThree, err := store.CreateUser(storage.CreateUserParams{DisplayName: "DJ Night", Email: "dj@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create third creator: %v", err)
	}

	lounge, err := store.CreateChannel(creatorOne.ID, "Coding Lounge", "technology", []string{"GoLang", "Backend"})
	if err != nil {
		t.Fatalf("create coding lounge: %v", err)
	}
	arcade, err := store.CreateChannel(creatorTwo.ID, "Arcade Stars", "gaming", []string{"retro", "speedrun"})
	if err != nil {
		t.Fatalf("create arcade stars: %v", err)
	}
	beats, err := store.CreateChannel(creatorThree.ID, "Midnight Beats", "music", []string{"Live", "Music"})
	if err != nil {
		t.Fatalf("create midnight beats: %v", err)
	}

	cases := []struct {
		name    string
		path    string
		wantIDs []string
	}{
		{name: "no filter", path: "/api/directory", wantIDs: []string{lounge.ID, arcade.ID, beats.ID}},
		{name: "title filter", path: "/api/directory?q=lounge", wantIDs: []string{lounge.ID}},
		{name: "owner filter", path: "/api/directory?q=RETROMASTER", wantIDs: []string{arcade.ID}},
		{name: "tag filter", path: "/api/directory?q=MuSiC", wantIDs: []string{beats.ID}},
		{name: "category search filter", path: "/api/directory?q=TECHNOLOGY", wantIDs: []string{lounge.ID}},
		{name: "exact category filter", path: "/api/directory?category=music", wantIDs: []string{beats.ID}},
		{name: "query within category filter", path: "/api/directory?q=beats&category=music", wantIDs: []string{beats.ID}},
		{name: "no matches", path: "/api/directory?q=unknown", wantIDs: []string{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			handler.Directory(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected status 200, got %d", rec.Code)
			}
			var resp directoryResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if len(resp.Channels) != len(tc.wantIDs) {
				t.Fatalf("expected %d channels, got %d", len(tc.wantIDs), len(resp.Channels))
			}
			for i, id := range tc.wantIDs {
				if resp.Channels[i].Channel.ID != id {
					t.Fatalf("expected channel %s at index %d, got %s", id, i, resp.Channels[i].Channel.ID)
				}
			}
		})
	}
}

func TestDirectoryFollowingRequiresAuthentication(t *testing.T) {
	handler, _ := newTestHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/api/directory/following", nil)
	rec := httptest.NewRecorder()

	handler.DirectoryFollowing(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401 for anonymous request, got %d", rec.Code)
	}
}

func TestDirectoryFeaturedReturnsFeaturedChannels(t *testing.T) {
	handler, store := newTestHandler(t)

	creatorOne, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator One", Email: "one@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create creator one: %v", err)
	}
	creatorTwo, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator Two", Email: "two@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create creator two: %v", err)
	}
	followerA, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Follower A", Email: "followera@example.com"})
	if err != nil {
		t.Fatalf("create follower A: %v", err)
	}
	followerB, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Follower B", Email: "followerb@example.com"})
	if err != nil {
		t.Fatalf("create follower B: %v", err)
	}

	channelOne, err := store.CreateChannel(creatorOne.ID, "First", "tech", []string{"go"})
	if err != nil {
		t.Fatalf("create first channel: %v", err)
	}
	channelTwo, err := store.CreateChannel(creatorTwo.ID, "Second", "music", []string{"dj"})
	if err != nil {
		t.Fatalf("create second channel: %v", err)
	}
	if _, err := store.UpdateChannel(channelOne.ID, storage.ChannelUpdate{LiveState: stringPtr("live")}); err != nil {
		t.Fatalf("set channel one live: %v", err)
	}
	if _, err := store.UpdateChannel(channelTwo.ID, storage.ChannelUpdate{LiveState: stringPtr("live")}); err != nil {
		t.Fatalf("set channel two live: %v", err)
	}

	if _, err := store.UpsertProfile(creatorOne.ID, storage.ProfileUpdate{FeaturedChannelID: stringPtr(channelOne.ID)}); err != nil {
		t.Fatalf("set featured channel one: %v", err)
	}
	if _, err := store.UpsertProfile(creatorTwo.ID, storage.ProfileUpdate{FeaturedChannelID: stringPtr(channelTwo.ID)}); err != nil {
		t.Fatalf("set featured channel two: %v", err)
	}

	if err := store.FollowChannel(followerA.ID, channelOne.ID); err != nil {
		t.Fatalf("follow channel one: %v", err)
	}
	if err := store.FollowChannel(followerB.ID, channelOne.ID); err != nil {
		t.Fatalf("second follow channel one: %v", err)
	}
	if err := store.FollowChannel(followerA.ID, channelTwo.ID); err != nil {
		t.Fatalf("follow channel two: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/directory/featured", nil)
	rec := httptest.NewRecorder()

	handler.DirectoryFeatured(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var resp directoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	want := []string{channelOne.ID, channelTwo.ID}
	if len(resp.Channels) != len(want) {
		t.Fatalf("expected %d featured channels, got %d", len(want), len(resp.Channels))
	}
	for i, id := range want {
		if resp.Channels[i].Channel.ID != id {
			t.Fatalf("expected channel %s at position %d, got %s", id, i, resp.Channels[i].Channel.ID)
		}
	}
}

func TestDirectoryLiveFiltersToLiveStates(t *testing.T) {
	handler, store := newTestHandler(t)

	creator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator", Email: "creator@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create creator: %v", err)
	}

	liveChannel, err := store.CreateChannel(creator.ID, "Live", "music", []string{"dj"})
	if err != nil {
		t.Fatalf("create live channel: %v", err)
	}
	startingChannel, err := store.CreateChannel(creator.ID, "Starting", "gaming", []string{"retro"})
	if err != nil {
		t.Fatalf("create starting channel: %v", err)
	}
	if _, err := store.UpdateChannel(liveChannel.ID, storage.ChannelUpdate{LiveState: stringPtr("live")}); err != nil {
		t.Fatalf("set live state: %v", err)
	}
	if _, err := store.UpdateChannel(startingChannel.ID, storage.ChannelUpdate{LiveState: stringPtr("starting")}); err != nil {
		t.Fatalf("set starting state: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/directory/live", nil)
	rec := httptest.NewRecorder()

	handler.DirectoryLive(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var resp directoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	want := []string{liveChannel.ID, startingChannel.ID}
	if len(resp.Channels) != len(want) {
		t.Fatalf("expected %d live channels, got %d", len(want), len(resp.Channels))
	}
	for i, id := range want {
		if resp.Channels[i].Channel.ID != id {
			t.Fatalf("expected channel %s at index %d, got %s", id, i, resp.Channels[i].Channel.ID)
		}
	}
}

func TestDirectoryTrendingOrdersByFollowers(t *testing.T) {
	handler, store := newTestHandler(t)

	creator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator", Email: "creator@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create creator: %v", err)
	}
	viewerOne, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer One", Email: "view1@example.com"})
	if err != nil {
		t.Fatalf("create viewer one: %v", err)
	}
	viewerTwo, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer Two", Email: "view2@example.com"})
	if err != nil {
		t.Fatalf("create viewer two: %v", err)
	}

	first, err := store.CreateChannel(creator.ID, "First", "music", []string{"dj"})
	if err != nil {
		t.Fatalf("create first channel: %v", err)
	}
	second, err := store.CreateChannel(creator.ID, "Second", "tech", []string{"go"})
	if err != nil {
		t.Fatalf("create second channel: %v", err)
	}
	if _, err := store.UpdateChannel(first.ID, storage.ChannelUpdate{LiveState: stringPtr("live")}); err != nil {
		t.Fatalf("set first live: %v", err)
	}
	if _, err := store.UpdateChannel(second.ID, storage.ChannelUpdate{LiveState: stringPtr("live")}); err != nil {
		t.Fatalf("set second live: %v", err)
	}

	if err := store.FollowChannel(viewerOne.ID, second.ID); err != nil {
		t.Fatalf("viewer one follow second: %v", err)
	}
	if err := store.FollowChannel(viewerTwo.ID, second.ID); err != nil {
		t.Fatalf("viewer two follow second: %v", err)
	}
	if err := store.FollowChannel(viewerOne.ID, first.ID); err != nil {
		t.Fatalf("viewer one follow first: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/directory/trending", nil)
	rec := httptest.NewRecorder()

	handler.DirectoryTrending(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var resp directoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	want := []string{second.ID, first.ID}
	if len(resp.Channels) != len(want) {
		t.Fatalf("expected %d trending channels, got %d", len(want), len(resp.Channels))
	}
	for i, id := range want {
		if resp.Channels[i].Channel.ID != id {
			t.Fatalf("expected channel %s at index %d, got %s", id, i, resp.Channels[i].Channel.ID)
		}
	}
}

func TestDirectoryCategoriesAggregatesLiveCategories(t *testing.T) {
	handler, store := newTestHandler(t)

	creator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator", Email: "creator@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create creator: %v", err)
	}

	musicLive, err := store.CreateChannel(creator.ID, "Music Live", "music", []string{"dj"})
	if err != nil {
		t.Fatalf("create music channel: %v", err)
	}
	musicStarting, err := store.CreateChannel(creator.ID, "Music Starting", "music", []string{"rock"})
	if err != nil {
		t.Fatalf("create starting channel: %v", err)
	}
	techOffline, err := store.CreateChannel(creator.ID, "Tech Offline", "tech", []string{"go"})
	if err != nil {
		t.Fatalf("create tech channel: %v", err)
	}

	if _, err := store.UpdateChannel(musicLive.ID, storage.ChannelUpdate{LiveState: stringPtr("live")}); err != nil {
		t.Fatalf("set music live: %v", err)
	}
	if _, err := store.UpdateChannel(musicStarting.ID, storage.ChannelUpdate{LiveState: stringPtr("starting")}); err != nil {
		t.Fatalf("set music starting: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/directory/categories", nil)
	rec := httptest.NewRecorder()

	handler.DirectoryCategories(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var resp categoryDirectoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if len(resp.Categories) != 1 {
		t.Fatalf("expected 1 category, got %d", len(resp.Categories))
	}
	if resp.Categories[0].Name != "music" {
		t.Fatalf("expected music category, got %s", resp.Categories[0].Name)
	}
	if resp.Categories[0].ChannelCount != 2 {
		t.Fatalf("expected channel count 2, got %d", resp.Categories[0].ChannelCount)
	}
	if resp.GeneratedAt == "" {
		t.Fatal("expected generatedAt to be populated")
	}

	_ = techOffline
}

func TestDirectoryRecommendedSortsByFollowers(t *testing.T) {
	handler, store := newTestHandler(t)

	creator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator", Email: "creator@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create creator: %v", err)
	}
	viewer, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer", Email: "viewer@example.com"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	viewerTwo, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer Two", Email: "viewer2@example.com"})
	if err != nil {
		t.Fatalf("create viewer two: %v", err)
	}

	first, err := store.CreateChannel(creator.ID, "First", "music", []string{"dj"})
	if err != nil {
		t.Fatalf("create first channel: %v", err)
	}
	second, err := store.CreateChannel(creator.ID, "Second", "tech", []string{"go"})
	if err != nil {
		t.Fatalf("create second channel: %v", err)
	}

	if err := store.FollowChannel(viewer.ID, second.ID); err != nil {
		t.Fatalf("viewer follow second: %v", err)
	}
	if err := store.FollowChannel(viewerTwo.ID, second.ID); err != nil {
		t.Fatalf("viewer two follow second: %v", err)
	}

	countingService := newCountingChannelsService(handler.ChannelsService)
	handler.ChannelsService = countingService

	req := httptest.NewRequest(http.MethodGet, "/api/directory/recommended", nil)
	rec := httptest.NewRecorder()

	handler.DirectoryRecommended(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var resp directoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	want := []string{second.ID, first.ID}
	if len(resp.Channels) != len(want) {
		t.Fatalf("expected %d recommended channels, got %d", len(want), len(resp.Channels))
	}
	for i, id := range want {
		if resp.Channels[i].Channel.ID != id {
			t.Fatalf("expected channel %s at index %d, got %s", id, i, resp.Channels[i].Channel.ID)
		}
	}

	if got := resp.Channels[0].FollowerCount; got != 2 {
		t.Fatalf("expected first channel follower count 2, got %d", got)
	}
	if got := resp.Channels[1].FollowerCount; got != 0 {
		t.Fatalf("expected second channel follower count 0, got %d", got)
	}

	if calls := countingService.CallsFor(first.ID); calls != 1 {
		t.Fatalf("expected CountFollowers called once for first channel, got %d", calls)
	}
	if calls := countingService.CallsFor(second.ID); calls != 1 {
		t.Fatalf("expected CountFollowers called once for second channel, got %d", calls)
	}
}

func TestDirectoryLiveRejectsNonGet(t *testing.T) {
	handler, _ := newTestHandler(t)

	req := httptest.NewRequest(http.MethodPost, "/api/directory/live", nil)
	rec := httptest.NewRecorder()

	handler.DirectoryLive(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status 405, got %d", rec.Code)
	}
}

func TestDirectoryFollowingListsLiveFollowedChannels(t *testing.T) {
	handler, store := newTestHandler(t)

	viewer, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer", Email: "viewer@example.com"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	creator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator", Email: "creator@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create creator: %v", err)
	}

	liveChannel, err := store.CreateChannel(creator.ID, "Live Now", "gaming", []string{"speedrun"})
	if err != nil {
		t.Fatalf("create live channel: %v", err)
	}
	startingChannel, err := store.CreateChannel(creator.ID, "Starting Soon", "music", []string{"dj"})
	if err != nil {
		t.Fatalf("create starting channel: %v", err)
	}
	offlineChannel, err := store.CreateChannel(creator.ID, "Offline Show", "tech", []string{"coding"})
	if err != nil {
		t.Fatalf("create offline channel: %v", err)
	}

	liveState := "live"
	if _, err := store.UpdateChannel(liveChannel.ID, storage.ChannelUpdate{LiveState: &liveState}); err != nil {
		t.Fatalf("set live state: %v", err)
	}
	startingState := "starting"
	if _, err := store.UpdateChannel(startingChannel.ID, storage.ChannelUpdate{LiveState: &startingState}); err != nil {
		t.Fatalf("set starting state: %v", err)
	}

	if err := store.FollowChannel(viewer.ID, offlineChannel.ID); err != nil {
		t.Fatalf("follow offline channel: %v", err)
	}
	if err := store.FollowChannel(viewer.ID, liveChannel.ID); err != nil {
		t.Fatalf("follow live channel: %v", err)
	}
	if err := store.FollowChannel(viewer.ID, startingChannel.ID); err != nil {
		t.Fatalf("follow starting channel: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/directory/following", nil)
	req = withUser(req, viewer)
	rec := httptest.NewRecorder()

	handler.DirectoryFollowing(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var resp directoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	wantIDs := []string{startingChannel.ID, liveChannel.ID}
	if len(resp.Channels) != len(wantIDs) {
		t.Fatalf("expected %d channels, got %d", len(wantIDs), len(resp.Channels))
	}
	for i, id := range wantIDs {
		if resp.Channels[i].Channel.ID != id {
			t.Fatalf("expected channel %s at index %d, got %s", id, i, resp.Channels[i].Channel.ID)
		}
	}
}

func TestOAuthProvidersEndpoint(t *testing.T) {
	handler, _ := newTestHandler(t)
	stub := &oauthStub{providers: []oauth.ProviderInfo{{Name: "test", DisplayName: "Test"}}}
	handler.OAuth = stub

	req := httptest.NewRequest(http.MethodGet, "/api/auth/oauth/providers", nil)
	rec := httptest.NewRecorder()
	handler.OAuthProviders(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	var payload struct {
		Providers []oauth.ProviderInfo `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(payload.Providers) != 1 || payload.Providers[0].Name != "test" {
		t.Fatalf("unexpected providers payload: %+v", payload.Providers)
	}
}

func TestOAuthStartEndpoint(t *testing.T) {
	handler, _ := newTestHandler(t)
	stub := &oauthStub{beginResult: oauth.BeginResult{URL: "https://auth.example.com", State: "state-123"}}
	handler.OAuth = stub

	body, _ := json.Marshal(oauthStartRequest{ReturnTo: "/control"})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/oauth/test/start", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.OAuthByProvider(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	stateCookie := findCookie(t, rec.Result().Cookies(), oauthStateCookie)
	if !stateCookie.HttpOnly || stateCookie.SameSite != http.SameSiteLaxMode || stateCookie.Value != "state-123" {
		t.Fatal("missing browser state binding")
	}
	if stub.lastBegin.provider != "test" {
		t.Fatalf("expected provider to be forwarded to stub, got %s", stub.lastBegin.provider)
	}
	if stub.lastBegin.returnTo != "/control" {
		t.Fatalf("expected return path /control, got %q", stub.lastBegin.returnTo)
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["url"] != "https://auth.example.com" {
		t.Fatalf("expected auth url in response, got %q", payload["url"])
	}
}

func TestOAuthCallbackRequiresBrowserState(t *testing.T) {
	h, _ := newTestHandler(t)
	h.OAuth = &oauthStub{}
	for _, cookie := range []string{"", "mismatch"} {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/oauth/test/callback?state=abc&code=xyz", nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: cookie})
		}
		rec := httptest.NewRecorder()
		h.OAuthByProvider(rec, req)
		if rec.Code != http.StatusBadRequest || len(rec.Result().Cookies()) != 0 {
			t.Fatal("unbound callback accepted")
		}
	}
}

func TestOAuthCallbackCreatesSession(t *testing.T) {
	handler, store := newTestHandler(t)
	stub := &oauthStub{completeResult: oauth.Completion{
		ReturnTo: "/dashboard",
		Profile: oauth.UserProfile{
			EmailVerified: true,
			Provider:      "test",
			Subject:       "sub-1",
			Email:         "viewer@example.com",
			DisplayName:   "Viewer",
		},
	}}
	handler.OAuth = stub

	req := httptest.NewRequest(http.MethodGet, "/api/auth/oauth/test/callback?state=abc&code=xyz", nil)
	req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "abc"})
	rec := httptest.NewRecorder()
	handler.OAuthByProvider(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect status, got %d", rec.Code)
	}
	if location := rec.Header().Get("Location"); location != "/dashboard?oauth=success" {
		t.Fatalf("expected success redirect, got %q", location)
	}
	cookie := findCookie(t, rec.Result().Cookies(), "bitriver_session")
	if cookie.Value == "" {
		t.Fatal("expected session cookie to be issued")
	}
	user, ok := store.FindUserByEmail("viewer@example.com")
	if !ok {
		t.Fatalf("expected user to be created via oauth")
	}
	if user.DisplayName != "Viewer" {
		t.Fatalf("expected display name Viewer, got %q", user.DisplayName)
	}
}

func TestSignupIssuesSecureCookieForTLSRequests(t *testing.T) {
	handler, _ := newTestHandler(t)

	signupPayload := map[string]string{
		"displayName": "Viewer",
		"email":       "secure@example.com",
		"password":    "supersecret",
	}
	body, _ := json.Marshal(signupPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/signup", bytes.NewReader(body))
	req.TLS = &tls.ConnectionState{}
	rec := httptest.NewRecorder()

	handler.Signup(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected signup status 201, got %d", rec.Code)
	}

	cookie := findCookie(t, rec.Result().Cookies(), "bitriver_session")
	if !cookie.Secure {
		t.Fatal("expected TLS signup to issue secure cookie")
	}
}

func TestRecordingEndpointsEndToEnd(t *testing.T) {
	handler, store := newTestHandler(t)

	creator, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Creator",
		Email:       "creator@example.com",
		Roles:       []string{"creator"},
	})
	if err != nil {
		t.Fatalf("CreateUser creator: %v", err)
	}
	channel, err := store.CreateChannel(creator.ID, "Playthrough", "gaming", []string{"rpg"})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	session, err := store.StartStream(channel.ID, []string{"1080p"})
	if err != nil {
		t.Fatalf("StartStream: %v", err)
	}
	if _, err := store.StopStream(channel.ID, 20); err != nil {
		t.Fatalf("StopStream: %v", err)
	}

	// Anonymous listing should hide unpublished recordings.
	req := httptest.NewRequest(http.MethodGet, "/api/recordings?channelId="+channel.ID, nil)
	rec := httptest.NewRecorder()
	handler.Recordings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	var anonymousList []recordingResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &anonymousList); err != nil {
		t.Fatalf("decode anonymous list: %v", err)
	}
	if len(anonymousList) != 0 {
		t.Fatalf("expected unpublished recordings to be hidden, got %d", len(anonymousList))
	}

	// Owner should see the recording.
	req = httptest.NewRequest(http.MethodGet, "/api/recordings?channelId="+channel.ID, nil)
	req = withUser(req, creator)
	rec = httptest.NewRecorder()
	handler.Recordings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for owner, got %d", rec.Code)
	}
	var ownerList []recordingResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ownerList); err != nil {
		t.Fatalf("decode owner list: %v", err)
	}
	if len(ownerList) != 1 {
		t.Fatalf("expected 1 recording, got %d", len(ownerList))
	}
	recordingID := ownerList[0].ID

	// Publish the recording.
	req = httptest.NewRequest(http.MethodPost, "/api/recordings/"+recordingID+"/publish", nil)
	req = withUser(req, creator)
	rec = httptest.NewRecorder()
	handler.RecordingByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected publish status 200, got %d", rec.Code)
	}
	var published recordingResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &published); err != nil {
		t.Fatalf("decode publish response: %v", err)
	}
	if published.PublishedAt == nil {
		t.Fatalf("expected publish timestamp")
	}

	// Anonymous listing should now include the recording.
	req = httptest.NewRequest(http.MethodGet, "/api/recordings?channelId="+channel.ID, nil)
	rec = httptest.NewRecorder()
	handler.Recordings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 after publish, got %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &anonymousList); err != nil {
		t.Fatalf("decode anonymous list after publish: %v", err)
	}
	if len(anonymousList) != 1 {
		t.Fatalf("expected 1 public recording, got %d", len(anonymousList))
	}

	// Create a clip export.
	clipPayload := clipExportRequest{Title: "   ", StartSeconds: 0, EndSeconds: 5}
	body, _ := json.Marshal(clipPayload)
	req = httptest.NewRequest(http.MethodPost, "/api/recordings/"+recordingID+"/clips", bytes.NewReader(body))
	req = withUser(req, creator)
	rec = httptest.NewRecorder()
	handler.RecordingByID(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected empty title status 400, got %d", rec.Code)
	}

	clipPayload = clipExportRequest{Title: "Intro", StartSeconds: 0, EndSeconds: 5}
	body, _ = json.Marshal(clipPayload)
	req = httptest.NewRequest(http.MethodPost, "/api/recordings/"+recordingID+"/clips", bytes.NewReader(body))
	req = withUser(req, creator)
	rec = httptest.NewRecorder()
	handler.RecordingByID(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected clip create status 201, got %d", rec.Code)
	}
	var clip clipExportResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &clip); err != nil {
		t.Fatalf("decode clip response: %v", err)
	}
	if clip.RecordingID != recordingID {
		t.Fatalf("expected clip recording id %s, got %s", recordingID, clip.RecordingID)
	}

	// Fetch recording details anonymously (should include clip summary).
	req = httptest.NewRequest(http.MethodGet, "/api/recordings/"+recordingID, nil)
	rec = httptest.NewRecorder()
	handler.RecordingByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected get status 200, got %d", rec.Code)
	}
	var fetched recordingResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &fetched); err != nil {
		t.Fatalf("decode recording: %v", err)
	}
	if len(fetched.Clips) != 1 || fetched.Clips[0].ID != clip.ID {
		t.Fatalf("expected clip summary in recording response")
	}

	// Anonymous clip listing should work for published recording.
	req = httptest.NewRequest(http.MethodGet, "/api/recordings/"+recordingID+"/clips", nil)
	rec = httptest.NewRecorder()
	handler.RecordingByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected clip list status 200, got %d", rec.Code)
	}
	var clipList []clipExportResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &clipList); err != nil {
		t.Fatalf("decode clip list: %v", err)
	}
	if len(clipList) != 1 {
		t.Fatalf("expected 1 clip, got %d", len(clipList))
	}

	// Owner deletes the recording.
	req = httptest.NewRequest(http.MethodDelete, "/api/recordings/"+recordingID, nil)
	req = withUser(req, creator)
	rec = httptest.NewRecorder()
	handler.RecordingByID(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected delete status 204, got %d", rec.Code)
	}

	// Ensure recording is gone from API.
	req = httptest.NewRequest(http.MethodGet, "/api/recordings?channelId="+channel.ID, nil)
	rec = httptest.NewRecorder()
	handler.Recordings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 after delete, got %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &anonymousList); err != nil {
		t.Fatalf("decode final list: %v", err)
	}
	if len(anonymousList) != 0 {
		t.Fatalf("expected no recordings after delete")
	}

	// Ensure session still intact
	sessions, err := store.ListStreamSessions(channel.ID)
	if err != nil {
		t.Fatalf("ListStreamSessions: %v", err)
	}
	if len(sessions) != 1 || sessions[0].ID != session.ID {
		t.Fatalf("expected original session to remain")
	}
}

func TestHealthReportsIngestStatus(t *testing.T) {
	handler, _ := newTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	handler.Health(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health payload: %v", err)
	}
	if payload["status"] != "ok" {
		t.Fatalf("expected overall status ok, got %v", payload["status"])
	}
	services, ok := payload["services"].([]interface{})
	if !ok {
		t.Fatalf("expected services array in response")
	}
	if len(services) == 0 {
		t.Fatalf("expected at least one health service entry")
	}

	components, ok := payload["components"].([]interface{})
	if !ok {
		t.Fatalf("expected components array in response")
	}
	if len(components) == 0 {
		t.Fatalf("expected component health entries")
	}
}

func TestHealthUsesCachedIngestStatusWhenAvailable(t *testing.T) {
	handler, store := newTestHandler(t)
	repo := &trackingIngestHealthRepository{
		Repository: store,
		cached:     []ingest.HealthStatus{{Component: "ovenmediaengine", Status: "ok"}},
		live:       []ingest.HealthStatus{{Component: "ovenmediaengine", Status: "error", Detail: "should not be used"}},
		cachedAt:   time.Now().UTC().Add(-1 * time.Minute),
	}
	handler.SystemService = repo

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	handler.Health(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if repo.liveCalls != 0 {
		t.Fatalf("expected /healthz to reuse cached ingest snapshot, got %d live calls", repo.liveCalls)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health payload: %v", err)
	}
	if payload["status"] != "ok" {
		t.Fatalf("expected cached ingest health to keep overall status ok, got %v", payload["status"])
	}

	services, ok := payload["services"].([]interface{})
	if !ok || len(services) != 1 {
		t.Fatalf("expected one cached service entry, got %T (%d)", payload["services"], len(services))
	}
	service, ok := services[0].(map[string]interface{})
	if !ok {
		t.Fatalf("unexpected service entry type %T", services[0])
	}
	if status, _ := service["status"].(string); status != "ok" {
		t.Fatalf("expected cached service status ok, got %s", status)
	}
}

func TestHealthFallsBackToLiveIngestStatusWhenCacheMissing(t *testing.T) {
	handler, store := newTestHandler(t)
	repo := &trackingIngestHealthRepository{
		Repository: store,
		live:       []ingest.HealthStatus{{Component: "ovenmediaengine", Status: "error", Detail: "offline"}},
	}
	handler.SystemService = repo

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	handler.Health(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if repo.liveCalls != 1 {
		t.Fatalf("expected /healthz to refresh ingest health when cache is empty, got %d live calls", repo.liveCalls)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health payload: %v", err)
	}
	if payload["status"] != "degraded" {
		t.Fatalf("expected live ingest failure to degrade health payload, got %v", payload["status"])
	}
}

func TestHealthIncludesDependencyStatuses(t *testing.T) {
	handler, _ := newTestHandler(t)
	handler.RateLimiter = pingFunc(func(context.Context) error { return nil })
	handler.ChatQueue = pingFunc(func(context.Context) error { return nil })

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	handler.Health(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health payload: %v", err)
	}

	components, ok := payload["components"].([]interface{})
	if !ok {
		t.Fatalf("expected components array in response")
	}
	if len(components) != 4 {
		t.Fatalf("expected 4 components, got %d", len(components))
	}

	statuses := make(map[string]map[string]interface{})
	for _, raw := range components {
		entry, ok := raw.(map[string]interface{})
		if !ok {
			t.Fatalf("unexpected component entry type %T", raw)
		}
		name, _ := entry["component"].(string)
		statuses[name] = entry
	}

	expected := []string{"datastore", "sessions", "rate_limiter", "chat_queue"}
	for _, name := range expected {
		entry, ok := statuses[name]
		if !ok {
			t.Fatalf("missing component %s", name)
		}
		if status, _ := entry["status"].(string); status != "ok" {
			t.Fatalf("expected component %s to be ok, got %s", name, status)
		}
		if errVal, hasErr := entry["error"]; hasErr && errVal != "" {
			t.Fatalf("expected no error for component %s, got %v", name, errVal)
		}
	}
}

func TestHealthReturnsOKStatusCodeWhenIngestIsDegraded(t *testing.T) {
	handler, store := newTestHandler(t)
	failingServices := []ingest.HealthStatus{{Component: "ovenmediaengine", Status: "error", Detail: "unreachable"}}
	handler.SystemService = ingestHealthRepository{Repository: store, health: failingServices}

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	handler.Health(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health payload: %v", err)
	}

	if payload["status"] != "degraded" {
		t.Fatalf("expected overall degraded status, got %v", payload["status"])
	}

	services, ok := payload["services"].([]interface{})
	if !ok {
		t.Fatalf("expected services array in response")
	}
	if len(services) != 1 {
		t.Fatalf("expected one service entry, got %d", len(services))
	}
	service, ok := services[0].(map[string]interface{})
	if !ok {
		t.Fatalf("unexpected service entry type %T", services[0])
	}
	if status, _ := service["status"].(string); status != "error" {
		t.Fatalf("expected service status error, got %s", status)
	}
}

func TestReadyIgnoresIngestHealth(t *testing.T) {
	handler, store := newTestHandler(t)
	failingServices := []ingest.HealthStatus{{Component: "transcoder", Status: "error", Detail: "offline"}}
	handler.SystemService = ingestHealthRepository{Repository: store, health: failingServices}

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()

	handler.Ready(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode ready payload: %v", err)
	}

	if payload["status"] != "ok" {
		t.Fatalf("expected overall status ok, got %v", payload["status"])
	}

	if _, exists := payload["services"]; exists {
		t.Fatalf("expected ready payload to exclude ingest services")
	}
}

func TestHealthDegradedWhenRepositoryPingFails(t *testing.T) {
	handler, store := newTestHandler(t)
	failing := failingRepository{Repository: store, err: errors.New("datastore unreachable")}
	handler.SystemService = failing
	handler.RateLimiter = pingFunc(func(context.Context) error { return nil })
	handler.ChatQueue = pingFunc(func(context.Context) error { return nil })

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.Health(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", rec.Code)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health payload: %v", err)
	}
	if payload["status"] != "degraded" {
		t.Fatalf("expected overall degraded status, got %v", payload["status"])
	}

	components, ok := payload["components"].([]interface{})
	if !ok {
		t.Fatalf("expected components array in response")
	}

	foundDatastore := false
	for _, raw := range components {
		entry, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if entry["component"] == "datastore" {
			foundDatastore = true
			if entry["status"] != "degraded" {
				t.Fatalf("expected datastore status degraded, got %v", entry["status"])
			}
			if !strings.Contains(fmt.Sprint(entry["error"]), "datastore unreachable") {
				t.Fatalf("expected datastore error message, got %v", entry["error"])
			}
		}
	}
	if !foundDatastore {
		t.Fatalf("expected datastore component entry")
	}
}

func TestReadyDegradedWhenRepositoryPingFails(t *testing.T) {
	handler, store := newTestHandler(t)
	failing := failingRepository{Repository: store, err: errors.New("datastore unreachable")}
	handler.SystemService = failing

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()

	handler.Ready(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", rec.Code)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode ready payload: %v", err)
	}
	if payload["status"] != "degraded" {
		t.Fatalf("expected overall degraded status, got %v", payload["status"])
	}
}

func TestHealthDegradedWhenRedisDependencyFails(t *testing.T) {
	handler, _ := newTestHandler(t)
	redisErr := errors.New("redis offline")
	handler.RateLimiter = pingFunc(func(context.Context) error { return redisErr })
	handler.ChatQueue = pingFunc(func(context.Context) error { return nil })

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.Health(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", rec.Code)
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health payload: %v", err)
	}
	if payload["status"] != "degraded" {
		t.Fatalf("expected overall degraded status, got %v", payload["status"])
	}

	components, ok := payload["components"].([]interface{})
	if !ok {
		t.Fatalf("expected components array in response")
	}

	for _, raw := range components {
		entry, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if entry["component"] == "rate_limiter" {
			if entry["status"] != "degraded" {
				t.Fatalf("expected rate limiter degraded, got %v", entry["status"])
			}
			if !strings.Contains(fmt.Sprint(entry["error"]), redisErr.Error()) {
				t.Fatalf("expected redis error message, got %v", entry["error"])
			}
			return
		}
	}
	t.Fatalf("expected rate limiter component entry")
}

func TestStatusAggregatesReadinessAndIngest(t *testing.T) {
	handler, store := newTestHandler(t)
	handler.RateLimiter = pingFunc(func(context.Context) error { return nil })
	handler.ChatQueue = pingFunc(func(context.Context) error { return nil })
	handler.SystemService = ingestHealthRepository{
		Repository: store,
		health: []ingest.HealthStatus{
			{Component: "srs", Status: "ok"},
			{Component: "transcoder", Status: "ok"},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()

	handler.Status(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var payload statusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode status payload: %v", err)
	}
	if payload.Status != "ready" {
		t.Fatalf("expected overall ready status, got %s", payload.Status)
	}
	if len(payload.Checks) != 6 {
		t.Fatalf("expected 6 checks, got %d", len(payload.Checks))
	}
	if len(payload.LogHints) == 0 {
		t.Fatalf("expected log hints to be present")
	}
	for _, check := range payload.Checks {
		if check.Remediation == "" {
			t.Fatalf("expected remediation message for %s", check.Name)
		}
		if check.CheckedAt.IsZero() {
			t.Fatalf("expected checkedAt to be set for %s", check.Name)
		}
	}
}

func TestStatusRefreshesIngestHealthEvenWhenCacheExists(t *testing.T) {
	handler, store := newTestHandler(t)
	repo := &trackingIngestHealthRepository{
		Repository: store,
		cached:     []ingest.HealthStatus{{Component: "ovenmediaengine", Status: "ok"}},
		live:       []ingest.HealthStatus{{Component: "ovenmediaengine", Status: "error", Detail: "offline"}},
		cachedAt:   time.Now().UTC().Add(-1 * time.Minute),
	}
	handler.SystemService = repo

	req := httptest.NewRequest(http.MethodGet, "/status", nil)
	rec := httptest.NewRecorder()

	handler.Status(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if repo.liveCalls != 1 {
		t.Fatalf("expected /status to refresh ingest health, got %d live calls", repo.liveCalls)
	}

	var payload statusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode status payload: %v", err)
	}
	if payload.Status != "down" {
		t.Fatalf("expected live ingest failure to mark status payload down, got %s", payload.Status)
	}

	var found bool
	for _, check := range payload.Checks {
		if check.Name != "ovenmediaengine" {
			continue
		}
		found = true
		if check.Status != "down" {
			t.Fatalf("expected refreshed ovenmediaengine check to be down, got %s", check.Status)
		}
		if check.Detail != "offline" {
			t.Fatalf("expected refreshed ovenmediaengine detail to match live probe, got %q", check.Detail)
		}
	}
	if !found {
		t.Fatalf("expected ovenmediaengine status check in payload")
	}
}

func TestStatusLogHintsUseComposeServices(t *testing.T) {
	compose, err := os.ReadFile("../../deploy/docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "docker compose --env-file .env -f deploy/docker-compose.yml logs --tail=100 "
	covered := map[string]bool{}
	for _, hint := range defaultLogHints() {
		services, ok := strings.CutPrefix(hint.Command, prefix)
		if !ok {
			t.Errorf("unexpected command for %s", hint.Label)
		}
		for _, name := range strings.Fields(services) {
			if !strings.Contains(string(compose), "\n  "+name+":") {
				t.Errorf("unknown Compose service %q", name)
			}
			covered[name] = true
		}
	}
	for _, name := range []string{"bitriver-live", "srs", "ome", "transcoder", "postgres", "redis", "viewer"} {
		if !covered[name] {
			t.Errorf("missing diagnostic command for %s", name)
		}
	}
}

func TestStatusSurfacesFailuresAndRemediation(t *testing.T) {
	handler, store := newTestHandler(t)
	failing := failingRepository{Repository: store, err: errors.New("datastore unreachable")}
	handler.SystemService = ingestHealthRepository{
		Repository: failing,
		health:     []ingest.HealthStatus{{Component: "transcoder", Status: "error", Detail: "worker stopped"}},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()

	handler.Status(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var payload statusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode status payload: %v", err)
	}
	if payload.Status != "down" {
		t.Fatalf("expected overall down status, got %s", payload.Status)
	}
	foundDatastore := false
	foundTranscoder := false
	for _, check := range payload.Checks {
		if check.Name == "datastore" && check.Status == "down" && strings.Contains(check.Detail, "datastore unreachable") {
			foundDatastore = true
		}
		if check.Name == "transcoder" && check.Status == "down" && strings.Contains(check.Detail, "worker stopped") {
			foundTranscoder = true
		}
	}
	if !foundDatastore || !foundTranscoder {
		t.Fatalf("expected datastore and transcoder failures in payload")
	}
	if len(payload.RecentFailures) < 2 {
		t.Fatalf("expected recent failures to include degraded components")
	}
	for _, failure := range payload.RecentFailures {
		if failure.Remediation == "" {
			t.Fatalf("expected remediation string for failure %s", failure.Name)
		}
	}
}

func findCookie(t *testing.T, cookies []*http.Cookie, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	t.Fatalf("cookie %q not found", name)
	return nil
}

func TestChannelStreamLifecycle(t *testing.T) {
	handler, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Alice",
		Email:       "alice@example.com",
		Roles:       []string{"creator"},
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	// Create channel via HTTP
	payload := map[string]interface{}{
		"ownerId":  user.ID,
		"title":    "My Channel",
		"category": "gaming",
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/channels", bytes.NewReader(body))
	req = withUser(req, user)
	rec := httptest.NewRecorder()
	handler.Channels(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected channel create status 201, got %d", rec.Code)
	}
	var channel channelResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &channel); err != nil {
		t.Fatalf("decode channel response: %v", err)
	}
	if channel.LiveState != "offline" {
		t.Fatalf("expected offline channel, got %s", channel.LiveState)
	}

	// Start stream
	startPayload := map[string]interface{}{"renditions": []string{"1080p"}}
	body, _ = json.Marshal(startPayload)
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/stream/start", bytes.NewReader(body))
	req = withUser(req, user)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected start status 201, got %d", rec.Code)
	}
	var session sessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode session response: %v", err)
	}
	if session.ChannelID != channel.ID {
		t.Fatalf("expected session channel %s, got %s", channel.ID, session.ChannelID)
	}

	// Stop stream
	stopPayload := map[string]interface{}{"peakConcurrent": 10}
	body, _ = json.Marshal(stopPayload)
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/stream/stop", bytes.NewReader(body))
	req = withUser(req, user)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected stop status 200, got %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode stop session: %v", err)
	}
	if session.PeakConcurrent != 10 {
		t.Fatalf("expected peak concurrent 10, got %d", session.PeakConcurrent)
	}
}

func TestSelfSignupUserCanCreateFirstChannelAndBecomeCreator(t *testing.T) {
	handler, store := newTestHandler(t)

	viewer, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Fresh Viewer",
		Email:       "fresh@example.com",
		Password:    "supersecret123",
		SelfSignup:  true,
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}
	if viewer.HasRole(roleCreator) {
		t.Fatal("expected new self-signup user to start without creator role")
	}

	payload := map[string]any{
		"title":    "Fresh Channel",
		"category": "Just Chatting",
		"tags":     []string{"launch"},
		"schedule": []map[string]any{
			{
				"title":           "Launch Show",
				"startsAt":        "2026-06-06T18:00:00Z",
				"durationMinutes": 75,
			},
		},
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/channels", bytes.NewReader(body))
	req = withUser(req, viewer)
	rec := httptest.NewRecorder()

	handler.Channels(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d", rec.Code)
	}

	var channel channelResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &channel); err != nil {
		t.Fatalf("decode channel response: %v", err)
	}
	if channel.OwnerID != viewer.ID {
		t.Fatalf("expected owner %s, got %s", viewer.ID, channel.OwnerID)
	}
	if channel.StreamKey == "" {
		t.Fatal("expected created channel to include stream key")
	}
	if len(channel.Schedule) != 1 || channel.Schedule[0].Title != "Launch Show" || channel.Schedule[0].DurationMinutes != 75 {
		t.Fatalf("expected created channel schedule, got %#v", channel.Schedule)
	}

	persistedUser, ok := store.GetUser(viewer.ID)
	if !ok {
		t.Fatalf("expected user %s to exist", viewer.ID)
	}
	if !persistedUser.HasRole(roleCreator) {
		t.Fatalf("expected user roles %v to include creator", persistedUser.Roles)
	}

	channels := store.ListChannels(viewer.ID, "")
	if len(channels) != 1 {
		t.Fatalf("expected one owned channel, got %d", len(channels))
	}
}

func TestViewerCannotCreateChannelForAnotherOwner(t *testing.T) {
	handler, store := newTestHandler(t)

	viewer, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
		Password:    "supersecret123",
		SelfSignup:  true,
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}
	target, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Target",
		Email:       "target@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser target: %v", err)
	}

	payload := map[string]any{
		"ownerId":  target.ID,
		"title":    "Hijack Attempt",
		"category": "gaming",
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/channels", bytes.NewReader(body))
	req = withUser(req, viewer)
	rec := httptest.NewRecorder()

	handler.Channels(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d", rec.Code)
	}

	if owned := store.ListChannels(target.ID, ""); len(owned) != 0 {
		t.Fatalf("expected target owner to keep zero channels, got %d", len(owned))
	}
}

func TestChannelStreamEndpointsUnavailableWithoutIngest(t *testing.T) {
	handler, store := newTestHandler(t)
	handler.StreamsService = ingestUnavailableRepo{Repository: store}

	creator, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Streamer",
		Email:       "streamer@example.com",
		Roles:       []string{"creator"},
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	channel, err := store.CreateChannel(creator.ID, "No Ingest", "gaming", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	startPayload := map[string]any{"renditions": []string{"720p"}}
	body, _ := json.Marshal(startPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/stream/start", bytes.NewReader(body))
	req = withUser(req, creator)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected start status 503, got %d", rec.Code)
	}

	stored, ok := store.GetChannel(channel.ID)
	if !ok {
		t.Fatalf("expected to reload channel %s", channel.ID)
	}
	if stored.LiveState != "offline" {
		t.Fatalf("expected offline channel after failed start, got %s", stored.LiveState)
	}
	if stored.CurrentSessionID != nil {
		t.Fatalf("expected current session to remain nil, got %v", stored.CurrentSessionID)
	}

	session, err := store.StartStream(channel.ID, []string{"720p"})
	if err != nil {
		t.Fatalf("StartStream: %v", err)
	}

	stopPayload := map[string]any{"peakConcurrent": 15}
	body, _ = json.Marshal(stopPayload)
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/stream/stop", bytes.NewReader(body))
	req = withUser(req, creator)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected stop status 503, got %d", rec.Code)
	}

	stored, ok = store.GetChannel(channel.ID)
	if !ok {
		t.Fatalf("expected to reload channel %s after stop", channel.ID)
	}
	if stored.CurrentSessionID == nil || *stored.CurrentSessionID != session.ID {
		t.Fatalf("expected current session to remain %s, got %v", session.ID, stored.CurrentSessionID)
	}
	if stored.LiveState != "live" {
		t.Fatalf("expected channel to remain live, got %s", stored.LiveState)
	}
}

func TestSRSHookRejectsMissingToken(t *testing.T) {
	handler, store := newTestHandler(t)
	handler.SRSHookToken = "secret"
	creator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Streamer", Email: "hook@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	channel, err := store.CreateChannel(creator.ID, "Hooked", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/srs-hook", strings.NewReader(fmt.Sprintf(`{"action":"on_publish","stream":"%s"}`, channel.StreamKey)))
	rec := httptest.NewRecorder()
	handler.SRSHook(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected unauthorized, got %d", rec.Code)
	}
}

func TestSRSHookCanonicalConnectRouteRequiresOnlyHookToken(t *testing.T) {
	handler, _ := newTestHandler(t)
	handler.SRSHookToken = "secret"

	req := httptest.NewRequest(http.MethodPost, "/api/ingest/srs/connect?token=secret", strings.NewReader(`{"action":"on_connect","client_id":"publisher"}`))
	rec := httptest.NewRecorder()
	handler.SRSHook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected connect status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var response srsHookResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode connect response: %v", err)
	}
	if response.Code != 0 || response.Action != "on_connect" {
		t.Fatalf("unexpected connect response: %+v", response)
	}
}

func TestSRSHookInfersActionFromCanonicalRoute(t *testing.T) {
	handler, store := newTestHandler(t)
	handler.SRSHookToken = "secret"
	creator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Streamer", Email: "canonical-hook@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	channel, err := store.CreateChannel(creator.ID, "Canonical Hook", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/ingest/srs/publish?token=secret&stream="+channel.StreamKey, nil)
	rec := httptest.NewRecorder()
	handler.SRSHook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected publish status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var response srsHookResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode publish response: %v", err)
	}
	if response.Code != 0 || response.Action != "on_publish" || response.ChannelID != channel.ID {
		t.Fatalf("unexpected publish response: %+v", response)
	}
}

func TestSRSHookPublicIDOnlyForViewerAccounting(t *testing.T) {
	handler, store := newTestHandler(t)
	handler.SRSHookToken = "secret"
	user, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator", Email: "srs@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatal(err)
	}
	channel, err := store.CreateChannel(user.ID, "Show", "gaming", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		action string
		want   int
	}{
		{"publish", http.StatusNotFound}, {"forward", http.StatusNotFound},
		{"unpublish", http.StatusNotFound}, {"play", http.StatusOK}, {"stop", http.StatusOK},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/ingest/srs/"+tc.action+"?token=secret&stream="+channel.ID, nil)
		handler.SRSHook(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s returned %d, want %d", tc.action, rec.Code, tc.want)
		}
	}
	if _, active := store.CurrentStreamSession(channel.ID); active {
		t.Error("unexpected active session")
	}
}

func TestSRSHookForwardMapsPrivateStreamKeyToPublicChannelID(t *testing.T) {
	handler, store := newTestHandler(t)
	handler.SRSHookToken = "secret"
	creator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Streamer", Email: "forward-hook@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	channel, err := store.CreateChannel(creator.ID, "Forwarded", "technology", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/ingest/srs/forward?token=secret&stream="+channel.StreamKey, nil)
	rec := httptest.NewRecorder()
	handler.SRSHook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected forward status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var response srsForwardResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode forward response: %v", err)
	}
	want := "rtmp://ome:1935/live/" + channel.ID
	if response.Code != 0 || len(response.Data.URLs) != 1 || response.Data.URLs[0] != want {
		t.Fatalf("unexpected forward response: %+v", response)
	}
	if strings.Contains(rec.Body.String(), channel.StreamKey) {
		t.Fatal("forward response must not expose the private stream key")
	}
}

func TestSRSHookPublishAndUnpublish(t *testing.T) {
	store, err := storage.NewStorage(t.TempDir()+"/store.json", storage.WithIngestController(ingest.NoopController{}), storage.WithIngestRetries(1, 0))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	useCases := service.NewStoreUseCases(store)
	handler := NewHandler(Dependencies{Sessions: auth.NewSessionManager(24 * time.Hour), AuthUsersService: useCases, ChannelsService: useCases, UploadsService: useCases, RecordingsService: useCases, ChatModerationService: useCases, LegalService: service.NewLegalService(store), StreamsService: useCases, ProfilesService: useCases, AnalyticsService: useCases, SystemService: useCases, MonetizationService: useCases, PaymentService: service.NewPaymentService(store, nil)})
	handler.SRSHookToken = "secret"
	handler.DefaultRenditions = []string{"720p"}
	creator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Streamer", Email: "hook2@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	channel, err := store.CreateChannel(creator.ID, "Hooked", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	publishBody := fmt.Sprintf(`{"action":"on_publish","stream":"%s"}`, channel.StreamKey)
	publishReq := httptest.NewRequest(http.MethodPost, "/api/ingest/srs-hook?token=secret", strings.NewReader(publishBody))
	publishRec := httptest.NewRecorder()
	handler.SRSHook(publishRec, publishReq)
	if publishRec.Code != http.StatusOK {
		t.Fatalf("expected publish status 200, got %d", publishRec.Code)
	}
	var publishResp srsHookResponse
	if err := json.Unmarshal(publishRec.Body.Bytes(), &publishResp); err != nil {
		t.Fatalf("decode publish response: %v", err)
	}
	if publishResp.ChannelID != channel.ID || publishResp.Action != "on_publish" || publishResp.SessionID == "" {
		t.Fatalf("unexpected publish response: %+v", publishResp)
	}
	if _, ok := store.CurrentStreamSession(channel.ID); !ok {
		t.Fatal("expected stream session after publish hook")
	}

	unpublishBody := fmt.Sprintf(`{"action":"on_unpublish","stream":"%s"}`, channel.StreamKey)
	unpublishReq := httptest.NewRequest(http.MethodPost, "/api/ingest/srs-hook", strings.NewReader(unpublishBody))
	unpublishReq.Header.Set("Authorization", "Bearer secret")
	unpublishRec := httptest.NewRecorder()
	handler.SRSHook(unpublishRec, unpublishReq)
	if unpublishRec.Code != http.StatusOK {
		t.Fatalf("expected unpublish status 200, got %d", unpublishRec.Code)
	}
	var unpublishResp sessionResponse
	if err := json.Unmarshal(unpublishRec.Body.Bytes(), &unpublishResp); err != nil {
		t.Fatalf("decode unpublish response: %v", err)
	}
	if unpublishResp.ChannelID != channel.ID || unpublishResp.PeakConcurrent != 0 {
		t.Fatalf("unexpected unpublish response: %+v", unpublishResp)
	}
	if unpublishResp.EndedAt == nil {
		t.Fatal("expected session to end after unpublish")
	}
	if _, ok := store.CurrentStreamSession(channel.ID); ok {
		t.Fatal("expected stream session to end after unpublish")
	}
	updated, ok := store.GetChannel(channel.ID)
	if !ok {
		t.Fatalf("expected channel to persist: %s", channel.ID)
	}
	if updated.LiveState != "offline" {
		t.Fatalf("expected offline live state after unpublish, got %s", updated.LiveState)
	}
}

func TestSRSHookSupportsQueryParamsWithoutBody(t *testing.T) {
	handler, store := newTestHandler(t)
	handler.SRSHookToken = "secret"

	creator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Streamer", Email: "hook3@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	channel, err := store.CreateChannel(creator.ID, "Hooked", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	publishURL := fmt.Sprintf("/api/ingest/srs-hook?action=on_publish&stream=%s&token=secret", channel.StreamKey)
	publishRec := httptest.NewRecorder()
	handler.SRSHook(publishRec, httptest.NewRequest(http.MethodPost, publishURL, nil))

	if publishRec.Code != http.StatusOK {
		t.Fatalf("expected publish status 200, got %d", publishRec.Code)
	}

	var publishResp srsHookResponse
	if err := json.Unmarshal(publishRec.Body.Bytes(), &publishResp); err != nil {
		t.Fatalf("decode publish response: %v", err)
	}
	if publishResp.ChannelID != channel.ID || publishResp.Action != "on_publish" || publishResp.SessionID == "" {
		t.Fatalf("unexpected publish response: %+v", publishResp)
	}

	unpublishURL := fmt.Sprintf("/api/ingest/srs-hook?action=on_unpublish&stream=%s&token=secret", channel.StreamKey)
	unpublishRec := httptest.NewRecorder()
	handler.SRSHook(unpublishRec, httptest.NewRequest(http.MethodPost, unpublishURL, nil))

	if unpublishRec.Code != http.StatusOK {
		t.Fatalf("expected unpublish status 200, got %d", unpublishRec.Code)
	}

	var unpublishResp sessionResponse
	if err := json.Unmarshal(unpublishRec.Body.Bytes(), &unpublishResp); err != nil {
		t.Fatalf("decode unpublish response: %v", err)
	}
	if unpublishResp.ChannelID != channel.ID || unpublishResp.ID == "" || unpublishResp.EndedAt == nil {
		t.Fatalf("unexpected unpublish response: %+v", unpublishResp)
	}
}

func TestRotateStreamKeyEndpoint(t *testing.T) {
	handler, store := newTestHandler(t)

	owner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Owner",
		Email:       "owner@example.com",
		Roles:       []string{"creator"},
	})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	admin, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Admin",
		Email:       "admin@example.com",
		Roles:       []string{"admin"},
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}

	viewer, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}

	channel, err := store.CreateChannel(owner.ID, "Studio", "gaming", []string{"retro"})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	originalKey := channel.StreamKey

	// Owner rotates key successfully.
	req := httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/stream/rotate", nil)
	req = withUser(req, owner)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected owner rotation status 200, got %d", rec.Code)
	}
	var resp channelResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode rotate response: %v", err)
	}
	if resp.StreamKey == "" {
		t.Fatal("expected rotated stream key in response")
	}
	if resp.StreamKey == originalKey {
		t.Fatalf("expected rotated stream key to differ from original %s", originalKey)
	}

	updated, ok := store.GetChannel(channel.ID)
	if !ok {
		t.Fatalf("channel %s missing after rotation", channel.ID)
	}
	if updated.StreamKey != resp.StreamKey {
		t.Fatalf("expected store stream key %s, got %s", resp.StreamKey, updated.StreamKey)
	}

	// Viewer without access is forbidden.
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/stream/rotate", nil)
	req = withUser(req, viewer)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected viewer rotation status 403, got %d", rec.Code)
	}

	// Admin can rotate even when not owner.
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/stream/rotate", nil)
	req = withUser(req, admin)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected admin rotation status 200, got %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode admin rotate response: %v", err)
	}
	if resp.StreamKey == updated.StreamKey {
		t.Fatalf("expected admin rotation to change stream key from %s", updated.StreamKey)
	}

	latest, ok := store.GetChannel(channel.ID)
	if !ok {
		t.Fatalf("channel %s missing after admin rotation", channel.ID)
	}
	if latest.StreamKey != resp.StreamKey {
		t.Fatalf("expected final stream key %s, got %s", resp.StreamKey, latest.StreamKey)
	}
}

func TestChannelsListPermissions(t *testing.T) {
	handler, store := newTestHandler(t)

	creator, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Creator",
		Email:       "creator@example.com",
		Roles:       []string{"creator"},
	})
	if err != nil {
		t.Fatalf("CreateUser creator: %v", err)
	}

	admin, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Admin",
		Email:       "admin@example.com",
		Roles:       []string{"admin"},
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}

	viewer, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}

	channel, err := store.CreateChannel(creator.ID, "Creator Channel", "gaming", []string{"retro"})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
	req = withUser(req, creator)
	rec := httptest.NewRecorder()
	handler.Channels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected creator list status 200, got %d", rec.Code)
	}
	var creatorResponse []channelResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &creatorResponse); err != nil {
		t.Fatalf("decode creator response: %v", err)
	}
	if len(creatorResponse) != 1 {
		t.Fatalf("expected one channel for creator, got %d", len(creatorResponse))
	}
	if creatorResponse[0].StreamKey == "" {
		t.Fatal("expected stream key for creator-owned channel")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels?ownerId="+creator.ID, nil)
	req = withUser(req, viewer)
	rec = httptest.NewRecorder()
	handler.Channels(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected viewer status 403, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels?ownerId="+creator.ID, nil)
	req = withUser(req, admin)
	rec = httptest.NewRecorder()
	handler.Channels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected admin list status 200, got %d", rec.Code)
	}
	var adminResponse []channelResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &adminResponse); err != nil {
		t.Fatalf("decode admin response: %v", err)
	}
	if len(adminResponse) != 1 {
		t.Fatalf("expected one channel for admin, got %d", len(adminResponse))
	}
	if adminResponse[0].StreamKey != channel.StreamKey {
		t.Fatalf("expected admin to receive stream key %s, got %s", channel.StreamKey, adminResponse[0].StreamKey)
	}
}

func TestChannelByIDTrailingSlashMatchesBaseRoute(t *testing.T) {
	handler, store := newTestHandler(t)

	owner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Owner",
		Email:       "owner@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}

	channel, err := store.CreateChannel(owner.ID, "Studio", "gaming", []string{"retro"})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	baseReq := httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID, nil)
	baseRec := httptest.NewRecorder()
	handler.ChannelByID(baseRec, baseReq)
	if baseRec.Code != http.StatusOK {
		t.Fatalf("expected base route status 200, got %d", baseRec.Code)
	}

	slashReq := httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/", nil)
	slashRec := httptest.NewRecorder()
	handler.ChannelByID(slashRec, slashReq)
	if slashRec.Code != http.StatusOK {
		t.Fatalf("expected trailing slash status 200, got %d", slashRec.Code)
	}

	var basePayload, slashPayload channelPublicResponse
	if err := json.Unmarshal(baseRec.Body.Bytes(), &basePayload); err != nil {
		t.Fatalf("decode base response: %v", err)
	}
	if err := json.Unmarshal(slashRec.Body.Bytes(), &slashPayload); err != nil {
		t.Fatalf("decode trailing slash response: %v", err)
	}
	if !reflect.DeepEqual(basePayload, slashPayload) {
		t.Fatalf("expected trailing slash response to match base route\nbase: %#v\nslash: %#v", basePayload, slashPayload)
	}
}

func TestChannelSchedulePatchPersistsAndPlaybackReturnsSchedule(t *testing.T) {
	handler, store := newTestHandler(t)

	owner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Owner",
		Email:       "owner@example.com",
		Roles:       []string{"creator"},
	})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Studio", "gaming", []string{"retro"})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	startsAt := time.Date(2026, 6, 5, 20, 0, 0, 0, time.UTC)
	body, _ := json.Marshal(map[string]interface{}{
		"schedule": []map[string]interface{}{
			{
				"title":           "Friday Night Runs",
				"startsAt":        startsAt.Format(time.RFC3339Nano),
				"durationMinutes": 120,
				"description":     "Community speedrun showcase",
			},
		},
	})
	req := httptest.NewRequest(http.MethodPatch, "/api/channels/"+channel.ID, bytes.NewReader(body))
	req = withUser(req, owner)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected patch status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var patchPayload channelResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &patchPayload); err != nil {
		t.Fatalf("decode patch response: %v", err)
	}
	if len(patchPayload.Schedule) != 1 {
		t.Fatalf("expected one schedule entry, got %d", len(patchPayload.Schedule))
	}
	if patchPayload.Schedule[0].ID == "" || patchPayload.Schedule[0].Title != "Friday Night Runs" || patchPayload.Schedule[0].StartsAt != startsAt.Format(time.RFC3339Nano) {
		t.Fatalf("unexpected patch schedule payload: %#v", patchPayload.Schedule[0])
	}

	playbackReq := httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/playback", nil)
	playbackRec := httptest.NewRecorder()
	handler.ChannelByID(playbackRec, playbackReq)
	if playbackRec.Code != http.StatusOK {
		t.Fatalf("expected playback status 200, got %d: %s", playbackRec.Code, playbackRec.Body.String())
	}

	var playback channelPlaybackResponse
	if err := json.Unmarshal(playbackRec.Body.Bytes(), &playback); err != nil {
		t.Fatalf("decode playback response: %v", err)
	}
	if len(playback.Channel.Schedule) != 1 || playback.Channel.Schedule[0].Title != "Friday Night Runs" {
		t.Fatalf("expected playback schedule to match patch response, got %#v", playback.Channel.Schedule)
	}
}

func TestChatEndpointsLimit(t *testing.T) {
	handler, store := newTestHandler(t)
	user, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Alice",
		Email:       "alice@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	channel, err := store.CreateChannel(user.ID, "My Channel", "", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	for i := 0; i < 3; i++ {
		payload := map[string]interface{}{
			"userId":  user.ID,
			"content": "message",
		}
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/chat", bytes.NewReader(body))
		req = withUser(req, user)
		rec := httptest.NewRecorder()
		handler.ChannelByID(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("expected chat status 201, got %d", rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/chat?limit=2", nil)
	req = withUser(req, user)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected chat list status 200, got %d", rec.Code)
	}
	var messages []chatMessageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &messages); err != nil {
		t.Fatalf("decode chat response: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(messages))
	}
	for _, m := range messages {
		if m.UserID != user.ID || m.User == nil || m.User.ID != user.ID || m.User.DisplayName != user.DisplayName || m.User.Role != "owner" || len(m.User.Badges) != 2 {
			t.Fatalf("history identity mismatch: %+v", m.User)
		}
	}
	if strings.Contains(rec.Body.String(), user.Email) || strings.Contains(rec.Body.String(), channel.StreamKey) {
		t.Fatal("unexpected private history field")
	}
}

func TestChatRoutesAuthorization(t *testing.T) {
	handler, store := newTestHandler(t)
	owner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Owner",
		Email:       "owner@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Test Channel", "", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	message, err := store.CreateChatMessage(channel.ID, owner.ID, "/me waves")
	if err != nil {
		t.Fatalf("CreateChatMessage: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/chat", nil)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected guest chat status 200, got %d", rec.Code)
	}
	var messages []chatMessageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &messages); err != nil {
		t.Fatalf("decode guest chat response: %v", err)
	}
	if len(messages) == 0 {
		t.Fatalf("expected messages in guest chat response")
	}

	payload := map[string]interface{}{
		"userId":  owner.ID,
		"content": "Unauthorized",
	}
	body, _ := json.Marshal(payload)
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/chat", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected anonymous chat post status 401, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/channels/"+channel.ID+"/chat/"+message.ID, nil)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected anonymous chat delete status 401, got %d", rec.Code)
	}
	if !messages[0].Action || messages[0].Content != "/me waves" {
		t.Fatalf("history did not restore the action: %v", messages)
	}
	handler.ChatGateway = chat.NewGateway(chat.GatewayConfig{Store: store})
	remove := func(actor domain.User, want int) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ChannelByID(rec, withUser(req, actor))
		if rec.Code != want {
			t.Fatalf("delete status %d, want %d", rec.Code, want)
		}
	}
	remove(domain.User{ID: "viewer"}, http.StatusForbidden)
	remove(domain.User{ID: "mod", Roles: []string{"moderator"}}, http.StatusForbidden)
	remove(owner, http.StatusNoContent)
	remove(owner, http.StatusNoContent) // Repeated file-store deletion is a no-op.
	if remaining, err := store.ListChatMessages(channel.ID, 0); err != nil || len(remaining) != 0 {
		t.Fatalf("history after removal: %v %v", remaining, err)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/chat/"+message.ID, nil)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected chat message GET status 405, got %d", rec.Code)
	}
}

func TestProfileEndpoints(t *testing.T) {
	handler, store := newTestHandler(t)
	owner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Streamer",
		Email:       "streamer@example.com",
		Roles:       []string{"creator"},
	})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	friend, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Friend",
		Email:       "friend@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser friend: %v", err)
	}
	viewer, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}
	admin, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Admin",
		Email:       "admin@example.com",
		Roles:       []string{"admin"},
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Main Stage", "music", []string{"live"})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	if _, err := store.StartStream(channel.ID, []string{"1080p"}); err != nil {
		t.Fatalf("StartStream: %v", err)
	}

	payload := map[string]interface{}{
		"displayName":       "Streamer Deluxe",
		"email":             "streamer+updates@example.com",
		"bio":               "Welcome to the cascade",
		"avatarUrl":         "https://cdn.example.com/avatar.png",
		"bannerUrl":         "https://cdn.example.com/banner.png",
		"featuredChannelId": channel.ID,
		"topFriends":        []string{friend.ID},
		"socialLinks":       []map[string]string{{"platform": "YouTube ", "url": "https://youtube.com/streamer "}},
		"donationAddresses": []map[string]string{{"currency": "eth", "address": "0xabc", "note": "Main"}},
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPut, "/api/profiles/"+owner.ID, bytes.NewReader(body))
	req = withUser(req, owner)
	rec := httptest.NewRecorder()
	handler.ProfileByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected profile upsert status 200, got %d", rec.Code)
	}

	var response profileViewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode profile response: %v", err)
	}
	if response.UserID != owner.ID {
		t.Fatalf("expected user id %s, got %s", owner.ID, response.UserID)
	}
	if response.DisplayName != payload["displayName"] {
		t.Fatalf("expected display name %s, got %s", payload["displayName"], response.DisplayName)
	}
	if response.FeaturedChannelID == nil || *response.FeaturedChannelID != channel.ID {
		t.Fatalf("expected featured channel %s", channel.ID)
	}
	if len(response.TopFriends) != 1 || response.TopFriends[0].UserID != friend.ID {
		t.Fatalf("expected top friend %s", friend.ID)
	}
	if len(response.DonationAddresses) != 1 || response.DonationAddresses[0].Currency != "ETH" {
		t.Fatalf("expected donation currency ETH")
	}
	if len(response.SocialLinks) != 1 {
		t.Fatalf("expected 1 social link, got %d", len(response.SocialLinks))
	}
	if response.SocialLinks[0].Platform != "YouTube" {
		t.Fatalf("expected platform to trim whitespace, got %s", response.SocialLinks[0].Platform)
	}
	if response.SocialLinks[0].URL != "https://youtube.com/streamer" {
		t.Fatalf("expected social link URL to be normalized, got %s", response.SocialLinks[0].URL)
	}
	if len(response.LiveChannels) != 1 || response.LiveChannels[0].ID != channel.ID {
		t.Fatalf("expected live channel %s", channel.ID)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/profiles/"+owner.ID, nil)
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ProfileByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected profile get status 200, got %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode profile get response: %v", err)
	}
	if len(response.Channels) != 1 {
		t.Fatalf("expected single channel on profile, got %d", len(response.Channels))
	}

	req = httptest.NewRequest(http.MethodGet, "/api/profiles/"+owner.ID, nil)
	rec = httptest.NewRecorder()
	handler.ProfileByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected public profile status 200, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/profiles/missing", nil)
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ProfileByID(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected missing profile status 404, got %d", rec.Code)
	}

	storedProfile, ok := store.GetProfile(owner.ID)
	if !ok {
		t.Fatalf("expected persisted profile for %s", owner.ID)
	}
	updatedOwner, ok := store.GetUser(owner.ID)
	if !ok {
		t.Fatalf("expected stored user for %s", owner.ID)
	}
	if updatedOwner.DisplayName != payload["displayName"] {
		t.Fatalf("expected user display name updated to %s", payload["displayName"])
	}
	if updatedOwner.Email != payload["email"] {
		t.Fatalf("expected user email updated to %s", payload["email"])
	}

	viewerPayload := map[string]interface{}{
		"bio": "viewer cannot edit others",
	}
	viewerBody, _ := json.Marshal(viewerPayload)
	req = httptest.NewRequest(http.MethodPut, "/api/profiles/"+owner.ID, bytes.NewReader(viewerBody))
	req = withUser(req, viewer)
	rec = httptest.NewRecorder()
	handler.ProfileByID(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected viewer forbidden status 403, got %d", rec.Code)
	}
	afterForbidden, ok := store.GetProfile(owner.ID)
	if !ok {
		t.Fatalf("expected profile to remain after forbidden update")
	}
	if !reflect.DeepEqual(storedProfile, afterForbidden) {
		t.Fatalf("expected profile to remain unchanged after forbidden update")
	}

	adminPayload := map[string]interface{}{
		"bio":       "Updated by admin",
		"avatarUrl": "https://cdn.example.com/admin-updated.png",
	}
	adminBody, _ := json.Marshal(adminPayload)
	req = httptest.NewRequest(http.MethodPut, "/api/profiles/"+owner.ID, bytes.NewReader(adminBody))
	req = withUser(req, admin)
	rec = httptest.NewRecorder()
	handler.ProfileByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected admin profile update status 200, got %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode admin profile response: %v", err)
	}
	if response.Bio != "Updated by admin" {
		t.Fatalf("expected bio updated by admin, got %s", response.Bio)
	}
	if response.AvatarURL != "https://cdn.example.com/admin-updated.png" {
		t.Fatalf("expected avatar updated by admin, got %s", response.AvatarURL)
	}
	adminUpdated, ok := store.GetProfile(owner.ID)
	if !ok {
		t.Fatalf("expected stored profile after admin update")
	}
	if adminUpdated.Bio != "Updated by admin" {
		t.Fatalf("expected stored profile bio updated by admin")
	}
	if adminUpdated.AvatarURL != "https://cdn.example.com/admin-updated.png" {
		t.Fatalf("expected stored profile avatar updated by admin")
	}

	viewerPayload = map[string]interface{}{
		"bio": "Just a viewer",
	}
	viewerBody, _ = json.Marshal(viewerPayload)
	req = httptest.NewRequest(http.MethodPut, "/api/profiles/"+viewer.ID, bytes.NewReader(viewerBody))
	req = withUser(req, viewer)
	rec = httptest.NewRecorder()
	handler.ProfileByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected viewer profile update status 200, got %d", rec.Code)
	}
}

func TestHandleUpsertProfileDonationValidation(t *testing.T) {
	setup := func(t *testing.T) (*Handler, *storage.Storage, domain.User) {
		t.Helper()
		handler, store := newTestHandler(t)
		owner, err := store.CreateUser(storage.CreateUserParams{
			DisplayName: "Owner",
			Email:       "owner@example.com",
			Roles:       []string{"creator"},
		})
		if err != nil {
			t.Fatalf("CreateUser owner: %v", err)
		}
		return handler, store, owner
	}

	t.Run("Bitcoin donations use the owner's validated receiving address", func(t *testing.T) {
		handler, store, owner := setup(t)
		channel, err := store.CreateChannel(owner.ID, "Test", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		const address = "bc1p0xlxvlhemja6c4dqv22uapctqupfhlxm9h8z3k2e72q4k9hcz7vqzk5jj0"
		put := func(actor domain.User, dest string, name string, want int) {
			t.Helper()
			body, _ := json.Marshal(map[string]any{"displayName": name, "donationAddresses": []map[string]string{{"currency": "btc", "address": dest}}})
			req := httptest.NewRequest(http.MethodPut, "/api/profiles/"+owner.ID, bytes.NewReader(body))
			rec := httptest.NewRecorder()
			handler.ProfileByID(rec, withUser(req, actor))
			if rec.Code != want {
				t.Fatalf("profile status %d, want %d", rec.Code, want)
			}
		}
		put(domain.User{ID: "other"}, address, "Other", http.StatusForbidden)
		put(owner, address, "Creator", http.StatusOK)
		put(owner, address+"?amount=1", "Bad update", http.StatusBadRequest)
		if saved, ok := store.GetUser(owner.ID); !ok || saved.DisplayName != "Creator" {
			t.Fatal("failed update changed the account")
		}
		rec := httptest.NewRecorder()
		handler.ChannelByID(rec, httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/playback", nil))
		var playback channelPlaybackResponse
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &playback) != nil || len(playback.DonationAddresses) != 1 || playback.DonationAddresses[0].Address != address || playback.DonationAddresses[0].Currency != "BTC" {
			t.Fatalf("unexpected public destinations: %v", playback.DonationAddresses)
		}
	})

	t.Run("valid donation payload", func(t *testing.T) {
		handler, _, owner := setup(t)
		payload := map[string]interface{}{
			"donationAddresses": []map[string]string{{
				"currency": "eth",
				"address":  "0xabc123",
				"note":     "primary wallet",
			}},
		}
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPut, "/api/profiles/"+owner.ID, bytes.NewReader(body))
		req = withUser(req, owner)
		rec := httptest.NewRecorder()
		handler.ProfileByID(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", rec.Code)
		}
		var resp profileViewResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if len(resp.DonationAddresses) != 1 {
			t.Fatalf("expected 1 donation address, got %d", len(resp.DonationAddresses))
		}
		if resp.DonationAddresses[0].Currency != "ETH" {
			t.Fatalf("expected currency to normalize to ETH, got %s", resp.DonationAddresses[0].Currency)
		}
	})

	t.Run("invalid donation currency", func(t *testing.T) {
		handler, _, owner := setup(t)
		payload := map[string]interface{}{
			"donationAddresses": []map[string]string{{
				"currency": "et1",
				"address":  "0xabc123",
			}},
		}
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPut, "/api/profiles/"+owner.ID, bytes.NewReader(body))
		req = withUser(req, owner)
		rec := httptest.NewRecorder()
		handler.ProfileByID(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected status 400, got %d", rec.Code)
		}
	})

	t.Run("invalid donation address", func(t *testing.T) {
		handler, _, owner := setup(t)
		payload := map[string]interface{}{
			"donationAddresses": []map[string]string{{
				"currency": "eth",
				"address":  "bad address",
			}},
		}
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPut, "/api/profiles/"+owner.ID, bytes.NewReader(body))
		req = withUser(req, owner)
		rec := httptest.NewRecorder()
		handler.ProfileByID(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected status 400, got %d", rec.Code)
		}
	})
}

func TestChatReportsAPI(t *testing.T) {
	handler, store := newTestHandler(t)
	owner, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	reporter, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Reporter", Email: "reporter@example.com"})
	if err != nil {
		t.Fatalf("create reporter: %v", err)
	}
	target, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Target", Email: "target@example.com"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Arena", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	queue := chat.NewMemoryQueue(8)
	handler.ChatGateway = chat.NewGateway(chat.GatewayConfig{Queue: queue, Store: store})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	go storage.NewChatWorker(store, queue, nil).WithStartedChannel(started).Run(ctx)
	<-started

	// Apply a ban to populate restrictions endpoint.
	if err := store.ApplyChatEvent(chat.Event{Type: chat.EventTypeModeration, Moderation: &chat.ModerationEvent{Action: chat.ModerationActionBan, ChannelID: channel.ID, ActorID: owner.ID, TargetID: target.ID, Reason: "spam"}, OccurredAt: time.Now().UTC()}); err != nil {
		t.Fatalf("apply ban: %v", err)
	}

	payload := chatReportRequest{TargetID: target.ID, Reason: "abuse"}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/chat/reports", bytes.NewReader(body))
	req = withUser(req, reporter)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected report submit 202, got %d", rec.Code)
	}
	var reportResp chatReportResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &reportResp); err != nil {
		t.Fatalf("decode report response: %v", err)
	}

	// Wait for worker to persist report.
	deadline := time.After(2 * time.Second)
	for {
		reports, err := store.ListChatReports(channel.ID, true)
		if err == nil && len(reports) > 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("timeout waiting for report persistence")
		case <-time.After(20 * time.Millisecond):
		}
	}
	req = httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/chat/reports", nil)
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected open reports status 200, got %d", rec.Code)
	}
	var openReports []chatReportResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &openReports); err != nil {
		t.Fatalf("decode open reports response: %v", err)
	}
	if len(openReports) != 1 || openReports[0].Status != "open" {
		t.Fatalf("expected open report, got %+v", openReports)
	}

	resolveBody, _ := json.Marshal(resolveChatReportRequest{Resolution: "handled"})
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/chat/moderation/reports/"+reportResp.ID+"/resolve", bytes.NewReader(resolveBody))
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected resolve status 200, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/chat/moderation/restrictions", nil)
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected restrictions status 200, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/chat/reports?status=all", nil)
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected list reports status 200, got %d", rec.Code)
	}
	var reports []chatReportResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &reports); err != nil {
		t.Fatalf("decode reports response: %v", err)
	}

	appealBody, _ := json.Marshal(createAppealRequest{Reason: "please review"})
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/chat/moderation/reports/"+reportResp.ID+"/appeals", bytes.NewReader(appealBody))
	req = withUser(req, reporter)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected appeal create status 201, got %d", rec.Code)
	}
	var createdAppeal appealResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &createdAppeal); err != nil {
		t.Fatalf("decode appeal response: %v", err)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/chat/moderation/appeals", nil)
	req = withUser(req, reporter)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected appeal list status 200, got %d", rec.Code)
	}
	var reporterAppeals []appealResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &reporterAppeals); err != nil {
		t.Fatalf("decode reporter appeals: %v", err)
	}
	if len(reporterAppeals) != 1 {
		t.Fatalf("expected reporter to see own appeal, got %d", len(reporterAppeals))
	}

	actionBody, _ := json.Marshal(appealActionRequest{Reason: "accepted"})
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/chat/moderation/appeals/"+createdAppeal.ID+"/resolve", bytes.NewReader(actionBody))
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected appeal resolve status 200, got %d", rec.Code)
	}
}

func TestChatModerationPostRequiresOwnerOrAdmin(t *testing.T) {
	handler, store := newTestHandler(t)
	owner, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	moderator, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Mod", Email: "mod@example.com"})
	if err != nil {
		t.Fatalf("create moderator: %v", err)
	}
	target, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Target", Email: "target@example.com"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Arena", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	queue := chat.NewMemoryQueue(4)
	handler.ChatGateway = chat.NewGateway(chat.GatewayConfig{Queue: queue, Store: store})

	payload := chatModerationRequest{Action: "ban", TargetID: target.ID}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/chat/moderation", bytes.NewReader(body))
	req = withUser(req, moderator)
	rec := httptest.NewRecorder()

	handler.ChannelByID(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected moderation post status 403, got %d", rec.Code)
	}
}

func TestChatModerationRestrictionsOmitExpiredTimeouts(t *testing.T) {
	handler, store := newTestHandler(t)

	owner, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Arena", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	queue := chat.NewMemoryQueue(4)
	handler.ChatGateway = chat.NewGateway(chat.GatewayConfig{Queue: queue, Store: store})
	active, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Active", Email: "active@example.com"})
	if err != nil {
		t.Fatalf("create active user: %v", err)
	}
	expired, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Expired", Email: "expired@example.com"})
	if err != nil {
		t.Fatalf("create expired user: %v", err)
	}

	now := time.Now().UTC()
	activeExpiry := now.Add(20 * time.Minute)
	expiredExpiry := now.Add(-5 * time.Minute)

	if err := store.ApplyChatEvent(chat.Event{
		Type: chat.EventTypeModeration,
		Moderation: &chat.ModerationEvent{
			Action:    chat.ModerationActionTimeout,
			ChannelID: channel.ID,
			ActorID:   owner.ID,
			TargetID:  active.ID,
			Reason:    "active",
			ExpiresAt: &activeExpiry,
		},
		OccurredAt: now.Add(-2 * time.Minute),
	}); err != nil {
		t.Fatalf("apply active timeout: %v", err)
	}

	if err := store.ApplyChatEvent(chat.Event{
		Type: chat.EventTypeModeration,
		Moderation: &chat.ModerationEvent{
			Action:    chat.ModerationActionTimeout,
			ChannelID: channel.ID,
			ActorID:   owner.ID,
			TargetID:  expired.ID,
			Reason:    "expired",
			ExpiresAt: &expiredExpiry,
		},
		OccurredAt: now.Add(-10 * time.Minute),
	}); err != nil {
		t.Fatalf("apply expired timeout: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/chat/moderation/restrictions", nil)
	req = withUser(req, owner)
	rec := httptest.NewRecorder()

	handler.ChannelByID(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected restrictions status 200, got %d", rec.Code)
	}

	var resp []chatRestrictionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode restrictions response: %v", err)
	}
	if len(resp) != 1 {
		t.Fatalf("expected 1 restriction, got %+v", resp)
	}
	if resp[0].TargetID != active.ID {
		t.Fatalf("expected restriction for active user, got %+v", resp[0])
	}
	if resp[0].ExpiresAt == nil {
		t.Fatalf("expected expiry timestamp for active timeout")
	}
	if _, err := time.Parse(time.RFC3339Nano, *resp[0].ExpiresAt); err != nil {
		t.Fatalf("expected RFC3339 expiry, got %q", *resp[0].ExpiresAt)
	}
}

func TestChatFiltersAPI(t *testing.T) {
	handler, store := newTestHandler(t)
	t.Setenv("BITRIVER_LIVE_CHAT_QUEUE_DRIVER", "memory")
	handler.ChatQueue = pingFunc(func(context.Context) error { return nil })
	handler.RateLimiter = pingFunc(func(context.Context) error { return nil })
	handler.ChatGateway = chat.NewGateway(chat.GatewayConfig{
		Queue: chat.NewMemoryQueue(32),
		Store: store,
	})
	owner, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Arena", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	healthReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	healthRec := httptest.NewRecorder()
	handler.Health(healthRec, healthReq)
	if healthRec.Code != http.StatusOK {
		t.Fatalf("expected health status 200, got %d", healthRec.Code)
	}
	var healthPayload map[string]interface{}
	if err := json.Unmarshal(healthRec.Body.Bytes(), &healthPayload); err != nil {
		t.Fatalf("decode health payload: %v", err)
	}
	components, ok := healthPayload["components"].([]interface{})
	if !ok {
		t.Fatalf("expected components array in health response")
	}
	statuses := make(map[string]map[string]interface{})
	for _, raw := range components {
		entry, ok := raw.(map[string]interface{})
		if !ok {
			t.Fatalf("unexpected component entry type %T", raw)
		}
		name, _ := entry["component"].(string)
		statuses[name] = entry
	}
	for _, name := range []string{"datastore", "sessions", "rate_limiter", "chat_queue"} {
		entry, ok := statuses[name]
		if !ok {
			t.Fatalf("missing component %s in health response", name)
		}
		if status, _ := entry["status"].(string); status != "ok" {
			t.Fatalf("expected component %s to be ok, got %s", name, status)
		}
		if errVal, hasErr := entry["error"]; hasErr && errVal != "" {
			t.Fatalf("expected no error for component %s, got %v", name, errVal)
		}
	}

	createBody, _ := json.Marshal(chatFilterRequest{Kind: "word", Pattern: "spoiler", Enabled: true})
	req := httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/chat/moderation/filters", bytes.NewReader(createBody))
	req = withUser(req, owner)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected create filter status 201, got %d", rec.Code)
	}

	var created chatFilterResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/chat/moderation/filters", nil)
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected list filters status 200, got %d", rec.Code)
	}
	var filters []chatFilterResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &filters); err != nil {
		t.Fatalf("decode filters response: %v", err)
	}
	if len(filters) != 1 {
		t.Fatalf("expected 1 filter, got %d", len(filters))
	}

	disable := false
	updateBody, _ := json.Marshal(chatFilterUpdateRequest{Enabled: &disable})
	req = httptest.NewRequest(http.MethodPatch, "/api/channels/"+channel.ID+"/chat/moderation/filters/"+created.ID, bytes.NewReader(updateBody))
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected update filter status 200, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/channels/"+channel.ID+"/chat/moderation/filters/"+created.ID, nil)
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected delete filter status 204, got %d", rec.Code)
	}
}

func TestMonetizationEndpoints(t *testing.T) {
	handler, store := newTestHandler(t)
	owner, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	supporter, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Supporter", Email: "supporter@example.com"})
	if err != nil {
		t.Fatalf("create supporter: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Arena", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	longMessage := strings.Repeat("m", storage.MaxTipMessageLength+1)
	badTipReq := createTipRequest{Amount: json.Number("10"), Currency: "USD", Provider: "stripe", Message: longMessage}
	body, _ := json.Marshal(badTipReq)
	req := httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/monetization/tips", bytes.NewReader(body))
	req = withUser(req, supporter)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected tip status 400 for long message, got %d", rec.Code)
	}

	tipReq := createTipRequest{Amount: json.Number("10"), Currency: "USD", Provider: "stripe", Message: "gg"}
	body, _ = json.Marshal(tipReq)
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/monetization/tips", bytes.NewReader(body))
	req = withUser(req, supporter)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected tip status 201, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/monetization/tips", nil)
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected tip list status 200, got %d", rec.Code)
	}

	subReq := createSubscriptionRequest{Tier: "gold", Provider: "stripe", Amount: json.Number("9.99"), Currency: "usd", DurationDays: 30, AutoRenew: true}
	body, _ = json.Marshal(subReq)
	req = httptest.NewRequest(http.MethodPost, "/api/channels/"+channel.ID+"/monetization/subscriptions", bytes.NewReader(body))
	req = withUser(req, supporter)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected subscription status 201, got %d", rec.Code)
	}
	var subResp subscriptionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &subResp); err != nil {
		t.Fatalf("decode subscription: %v", err)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/monetization/subscriptions", nil)
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected subscription list status 200, got %d", rec.Code)
	}

	cancelURL := "/api/channels/" + channel.ID + "/monetization/subscriptions/" + subResp.ID
	req = httptest.NewRequest(http.MethodDelete, cancelURL, nil)
	req = withUser(req, supporter)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected cancel status 200, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/channels/"+channel.ID+"/monetization/subscriptions?status=all", nil)
	req = withUser(req, owner)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected subscription history status 200, got %d", rec.Code)
	}
	var subs []subscriptionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &subs); err != nil {
		t.Fatalf("decode subscriptions response: %v", err)
	}
	if len(subs) != 1 || subs[0].Status != "cancelled" {
		t.Fatalf("expected cancelled subscription, got %+v", subs)
	}
}

func TestChannelSubscribeEndpointTogglesState(t *testing.T) {
	handler, store := newTestHandler(t)

	owner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Owner",
		Email:       "owner@example.com",
		Roles:       []string{"creator"},
	})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Chill", "music", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	viewer, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}

	path := fmt.Sprintf("/api/channels/%s/subscribe", channel.ID)

	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected GET status 200, got %d", rec.Code)
	}
	var initial subscriptionStateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &initial); err != nil {
		t.Fatalf("decode initial subscription state: %v", err)
	}
	if initial.Subscribers != 0 || initial.Subscribed {
		t.Fatalf("expected zero subscribers and unsubscribed state, got %+v", initial)
	}

	req = httptest.NewRequest(http.MethodPost, path, nil)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected POST without auth to return 401, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, path, nil)
	req = withUser(req, viewer)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected POST status 200, got %d", rec.Code)
	}
	var subscribed subscriptionStateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &subscribed); err != nil {
		t.Fatalf("decode subscribed state: %v", err)
	}
	if !subscribed.Subscribed || subscribed.Subscribers != 1 {
		t.Fatalf("expected subscribed state with one subscriber, got %+v", subscribed)
	}
	if subscribed.RenewsAt == nil || *subscribed.RenewsAt == "" {
		t.Fatalf("expected renewsAt timestamp, got %+v", subscribed)
	}

	req = httptest.NewRequest(http.MethodDelete, path, nil)
	req = withUser(req, viewer)
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected DELETE status 200, got %d", rec.Code)
	}
	var unsubscribed subscriptionStateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &unsubscribed); err != nil {
		t.Fatalf("decode unsubscribed state: %v", err)
	}
	if unsubscribed.Subscribed || unsubscribed.Subscribers != 0 {
		t.Fatalf("expected unsubscribed state with zero subscribers, got %+v", unsubscribed)
	}
}

func TestChannelPlaybackIncludesSubscriptionState(t *testing.T) {
	handler, store := newTestHandler(t)

	owner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Owner",
		Email:       "owner@example.com",
		Roles:       []string{"creator"},
	})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	donation := []domain.CryptoAddress{{Currency: "eth", Address: "0xabc123", Note: "Main"}}
	if _, err := store.UpsertProfile(owner.ID, storage.ProfileUpdate{DonationAddresses: &donation}); err != nil {
		t.Fatalf("UpsertProfile donation: %v", err)
	}
	if profile, ok := store.GetProfile(owner.ID); !ok || len(profile.DonationAddresses) == 0 {
		t.Fatalf("handler store missing donation addresses for %s", owner.ID)
	}
	channel, err := store.CreateChannel(owner.ID, "Ambient", "music", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	viewer, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}

	_, err = store.CreateSubscription(storage.CreateSubscriptionParams{
		ChannelID: channel.ID,
		UserID:    viewer.ID,
		Tier:      "VIP",
		Provider:  "internal",
		Amount:    domain.MustParseMoney("5"),
		Currency:  "USD",
		Duration:  30 * 24 * time.Hour,
		AutoRenew: true,
	})
	if err != nil {
		t.Fatalf("CreateSubscription: %v", err)
	}

	path := fmt.Sprintf("/api/channels/%s/playback", channel.ID)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req = withUser(req, viewer)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected playback status 200, got %d", rec.Code)
	}

	var payload channelPlaybackResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode playback response: %v", err)
	}
	if payload.Subscription == nil {
		t.Fatal("expected playback to include subscription block")
	}
	if !payload.Subscription.Subscribed {
		t.Fatalf("expected subscribed state, got %+v", payload.Subscription)
	}
	if payload.Subscription.Subscribers != 1 {
		t.Fatalf("expected subscriber count of 1, got %+v", payload.Subscription)
	}
	if payload.Subscription.Tier != "VIP" {
		t.Fatalf("expected tier VIP, got %+v", payload.Subscription)
	}
	if payload.Subscription.RenewsAt == nil || *payload.Subscription.RenewsAt == "" {
		t.Fatalf("expected renewsAt timestamp, got %+v", payload.Subscription)
	}
	if len(payload.DonationAddresses) != 1 {
		t.Fatalf("expected 1 donation address, got %d", len(payload.DonationAddresses))
	}
	donationResp := payload.DonationAddresses[0]
	if donationResp.Currency != "ETH" {
		t.Fatalf("expected donation currency ETH, got %s", donationResp.Currency)
	}
	if donationResp.Address != "0xabc123" {
		t.Fatalf("expected donation address 0xabc123, got %s", donationResp.Address)
	}
	if donationResp.Note != "Main" {
		t.Fatalf("expected donation note Main, got %s", donationResp.Note)
	}
}

func TestChannelVodsReturnPublishedRecordings(t *testing.T) {
	handler, store := newTestHandler(t)

	owner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Owner",
		Email:       "owner@example.com",
		Roles:       []string{"creator"},
	})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Archive", "gaming", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	if _, err := store.StartStream(channel.ID, []string{"1080p"}); err != nil {
		t.Fatalf("StartStream: %v", err)
	}
	if _, err := store.StopStream(channel.ID, 42); err != nil {
		t.Fatalf("StopStream: %v", err)
	}
	recordings, err := store.ListRecordings(channel.ID, true)
	if err != nil {
		t.Fatalf("ListRecordings: %v", err)
	}
	if len(recordings) == 0 {
		t.Fatal("expected at least one recording")
	}
	published, err := store.PublishRecording(recordings[0].ID)
	if err != nil {
		t.Fatalf("PublishRecording: %v", err)
	}
	upload, err := store.CreateUpload(storage.CreateUploadParams{
		ChannelID:   channel.ID,
		Title:       "Recording upload",
		Filename:    "recording.mp4",
		SizeBytes:   1024,
		PlaybackURL: "http://example.com/recording.mp4",
	})
	if err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}
	status := "completed"
	if _, err := store.UpdateUpload(upload.ID, storage.UploadUpdate{RecordingID: &published.ID, Status: &status}); err != nil {
		t.Fatalf("UpdateUpload: %v", err)
	}

	if _, err := store.StartStream(channel.ID, []string{"720p"}); err != nil {
		t.Fatalf("StartStream second: %v", err)
	}
	if _, err := store.StopStream(channel.ID, 24); err != nil {
		t.Fatalf("StopStream second: %v", err)
	}

	path := fmt.Sprintf("/api/channels/%s/vods", channel.ID)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected VOD status 200, got %d", rec.Code)
	}

	var payload vodCollectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode VOD payload: %v", err)
	}
	if payload.ChannelID != channel.ID {
		t.Fatalf("expected channelId %s, got %s", channel.ID, payload.ChannelID)
	}
	if len(payload.Items) != 1 {
		t.Fatalf("expected exactly one published VOD, got %d", len(payload.Items))
	}
	item := payload.Items[0]
	if item.ID != published.ID {
		t.Fatalf("expected VOD %s, got %s", published.ID, item.ID)
	}
	if item.PublishedAt == nil || *item.PublishedAt == "" {
		t.Fatal("expected publishedAt to be populated")
	}
	if item.DurationSeconds != published.DurationSeconds {
		t.Fatalf("expected duration %d, got %d", published.DurationSeconds, item.DurationSeconds)
	}
}

func TestChannelVodsHideUploadRecordingsUntilPublished(t *testing.T) {
	handler, store := newTestHandler(t)

	owner, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Owner", Email: "owner-vod@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Upload Archive", "gaming", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	upload, err := store.CreateUpload(storage.CreateUploadParams{ChannelID: channel.ID, Title: "Upload VOD", Filename: "upload.mp4", SizeBytes: 256})
	if err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}
	completedAt := time.Now().UTC()
	recording, err := store.EnsureUploadRecording(upload.ID, "https://vod.example.com/upload.m3u8", completedAt)
	if err != nil {
		t.Fatalf("EnsureUploadRecording: %v", err)
	}
	ready := "ready"
	if _, err := store.UpdateUpload(upload.ID, storage.UploadUpdate{Status: &ready, RecordingID: &recording.ID, PlaybackURL: &recording.PlaybackBaseURL, CompletedAt: &completedAt}); err != nil {
		t.Fatalf("UpdateUpload ready: %v", err)
	}

	path := fmt.Sprintf("/api/channels/%s/vods", channel.ID)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected VOD status 200, got %d", rec.Code)
	}
	var hidden vodCollectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &hidden); err != nil {
		t.Fatalf("decode hidden VOD payload: %v", err)
	}
	if len(hidden.Items) != 0 {
		t.Fatalf("expected unpublished upload VOD to stay hidden, got %d items", len(hidden.Items))
	}

	published, err := store.PublishRecording(recording.ID)
	if err != nil {
		t.Fatalf("PublishRecording: %v", err)
	}
	rec = httptest.NewRecorder()
	handler.ChannelByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected VOD status 200 after publish, got %d", rec.Code)
	}
	var visible vodCollectionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &visible); err != nil {
		t.Fatalf("decode visible VOD payload: %v", err)
	}
	if len(visible.Items) != 1 {
		t.Fatalf("expected published upload VOD to be visible, got %d items", len(visible.Items))
	}
	if visible.Items[0].ID != published.ID {
		t.Fatalf("expected VOD %s, got %s", published.ID, visible.Items[0].ID)
	}
}

func TestModerationQueueLifecycle(t *testing.T) {
	handler, store := newTestHandler(t)

	admin, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Admin",
		Email:       "admin@example.com",
		Roles:       []string{"admin"},
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}
	reporter, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Reporter",
		Email:       "reporter@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser reporter: %v", err)
	}
	target, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Target",
		Email:       "target@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser target: %v", err)
	}
	channel, err := store.CreateChannel(admin.ID, "Studio", "", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	message, err := store.CreateChatMessage(channel.ID, target.ID, "spam message")
	if err != nil {
		t.Fatalf("CreateChatMessage: %v", err)
	}
	report, err := store.CreateChatReport(channel.ID, reporter.ID, target.ID, "spam", message.ID, "")
	if err != nil {
		t.Fatalf("CreateChatReport: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/moderation/queue", nil)
	req = withUser(req, admin)
	rec := httptest.NewRecorder()
	handler.ModerationQueue(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected moderation queue status 200, got %d", rec.Code)
	}
	var initial moderationQueueResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &initial); err != nil {
		t.Fatalf("decode moderation queue: %v", err)
	}
	if len(initial.Queue) != 1 {
		t.Fatalf("expected one queued flag, got %d", len(initial.Queue))
	}
	flag := initial.Queue[0]
	if flag.ID != report.ID {
		t.Fatalf("expected flag id %s, got %s", report.ID, flag.ID)
	}
	if flag.Reporter == nil || flag.Reporter.DisplayName != reporter.DisplayName {
		t.Fatalf("expected reporter display name %q", reporter.DisplayName)
	}
	if flag.ChannelTitle != "Studio" {
		t.Fatalf("expected channel title Studio, got %s", flag.ChannelTitle)
	}

	body, _ := json.Marshal(map[string]string{"resolution": "dismiss"})
	req = httptest.NewRequest(http.MethodPost, "/api/moderation/queue/"+report.ID, bytes.NewReader(body))
	req = withUser(req, admin)
	rec = httptest.NewRecorder()
	handler.ModerationQueueByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected resolve status 200, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/moderation/queue", nil)
	req = withUser(req, admin)
	rec = httptest.NewRecorder()
	handler.ModerationQueue(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected moderation queue status 200, got %d", rec.Code)
	}
	var resolved moderationQueueResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resolved); err != nil {
		t.Fatalf("decode resolved queue: %v", err)
	}
	if len(resolved.Queue) != 0 {
		t.Fatalf("expected empty queue after resolution, got %d", len(resolved.Queue))
	}
	if len(resolved.Actions) == 0 {
		t.Fatal("expected recent moderation actions")
	}
	action := resolved.Actions[0]
	if action.Action != "dismiss" {
		t.Fatalf("expected action dismiss, got %s", action.Action)
	}
	if action.Moderator == nil || action.Moderator.ID != admin.ID {
		t.Fatalf("expected moderator id %s", admin.ID)
	}
}

func TestModerationQueuePagination(t *testing.T) {
	handler, store := newTestHandler(t)

	admin, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Admin",
		Email:       "admin@example.com",
		Roles:       []string{"admin"},
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}
	reporter, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Reporter",
		Email:       "reporter@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser reporter: %v", err)
	}
	target, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Target",
		Email:       "target@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser target: %v", err)
	}
	channel, err := store.CreateChannel(admin.ID, "Studio", "", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	messageOne, err := store.CreateChatMessage(channel.ID, target.ID, "spam message one")
	if err != nil {
		t.Fatalf("CreateChatMessage: %v", err)
	}
	reportOne, err := store.CreateChatReport(channel.ID, reporter.ID, target.ID, "spam", messageOne.ID, "")
	if err != nil {
		t.Fatalf("CreateChatReport: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	messageTwo, err := store.CreateChatMessage(channel.ID, target.ID, "spam message two")
	if err != nil {
		t.Fatalf("CreateChatMessage: %v", err)
	}
	reportTwo, err := store.CreateChatReport(channel.ID, reporter.ID, target.ID, "spam", messageTwo.ID, "")
	if err != nil {
		t.Fatalf("CreateChatReport: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/moderation/queue?limit=1", nil)
	req = withUser(req, admin)
	rec := httptest.NewRecorder()
	handler.ModerationQueue(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected moderation queue status 200, got %d", rec.Code)
	}
	var firstPage moderationQueueResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &firstPage); err != nil {
		t.Fatalf("decode moderation queue: %v", err)
	}
	if len(firstPage.Queue) != 1 {
		t.Fatalf("expected one queued flag, got %d", len(firstPage.Queue))
	}
	if !firstPage.QueueMeta.HasMore {
		t.Fatal("expected more queue pages")
	}
	if firstPage.QueueMeta.NextCursor == "" {
		t.Fatal("expected queue nextCursor to be populated")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/moderation/queue?limit=1&cursor="+firstPage.QueueMeta.NextCursor, nil)
	req = withUser(req, admin)
	rec = httptest.NewRecorder()
	handler.ModerationQueue(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected moderation queue status 200, got %d", rec.Code)
	}
	var secondPage moderationQueueResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &secondPage); err != nil {
		t.Fatalf("decode moderation queue: %v", err)
	}
	if len(secondPage.Queue) != 1 {
		t.Fatalf("expected one queued flag, got %d", len(secondPage.Queue))
	}
	if secondPage.QueueMeta.HasMore {
		t.Fatal("expected no further queue pages")
	}
	if secondPage.Queue[0].ID == firstPage.Queue[0].ID {
		t.Fatalf("expected different queue item on page two")
	}
	if secondPage.Queue[0].ID != reportOne.ID && secondPage.Queue[0].ID != reportTwo.ID {
		t.Fatalf("unexpected report id %s", secondPage.Queue[0].ID)
	}
}

func TestModerationAutoModPagination(t *testing.T) {
	handler, store := newTestHandler(t)

	admin, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Admin",
		Email:       "admin@example.com",
		Roles:       []string{"admin"},
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}
	user, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}
	channel, err := store.CreateChannel(admin.ID, "Studio", "", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	now := time.Now().UTC()
	if err := store.ApplyChatEvent(chat.Event{
		Type: chat.EventTypeAutoMod,
		AutoMod: &chat.AutoModEvent{
			ID:        "auto-1",
			ChannelID: channel.ID,
			UserID:    user.ID,
			Message:   "spam link",
			Action:    "blocked",
			CreatedAt: now.Add(-2 * time.Minute),
		},
		OccurredAt: now.Add(-2 * time.Minute),
	}); err != nil {
		t.Fatalf("ApplyChatEvent auto-1: %v", err)
	}
	if err := store.ApplyChatEvent(chat.Event{
		Type: chat.EventTypeAutoMod,
		AutoMod: &chat.AutoModEvent{
			ID:        "auto-2",
			ChannelID: channel.ID,
			UserID:    user.ID,
			Message:   "spam mention",
			Action:    "blocked",
			CreatedAt: now.Add(-1 * time.Minute),
		},
		OccurredAt: now.Add(-1 * time.Minute),
	}); err != nil {
		t.Fatalf("ApplyChatEvent auto-2: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/moderation/automod?limit=1", nil)
	req = withUser(req, admin)
	rec := httptest.NewRecorder()
	handler.ModerationAutoMod(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected moderation automod status 200, got %d", rec.Code)
	}
	var firstPage moderationAutoModPageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &firstPage); err != nil {
		t.Fatalf("decode moderation automod: %v", err)
	}
	if len(firstPage.Actions) != 1 {
		t.Fatalf("expected one automod action, got %d", len(firstPage.Actions))
	}
	if !firstPage.Meta.HasMore {
		t.Fatal("expected more automod pages")
	}
	if firstPage.Meta.NextCursor == "" {
		t.Fatal("expected automod nextCursor to be populated")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/moderation/automod?limit=1&cursor="+firstPage.Meta.NextCursor, nil)
	req = withUser(req, admin)
	rec = httptest.NewRecorder()
	handler.ModerationAutoMod(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected moderation automod status 200, got %d", rec.Code)
	}
	var secondPage moderationAutoModPageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &secondPage); err != nil {
		t.Fatalf("decode moderation automod: %v", err)
	}
	if len(secondPage.Actions) != 1 {
		t.Fatalf("expected one automod action, got %d", len(secondPage.Actions))
	}
	if secondPage.Meta.HasMore {
		t.Fatal("expected no further automod pages")
	}
	if secondPage.Actions[0].ID == firstPage.Actions[0].ID {
		t.Fatalf("expected different automod action on page two")
	}
}

func TestAnalyticsOverview(t *testing.T) {
	handler, store := newTestHandler(t)

	admin, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Admin",
		Email:       "admin@example.com",
		Roles:       []string{"admin"},
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}
	creator, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Creator",
		Email:       "creator@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser creator: %v", err)
	}
	viewer, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Viewer",
		Email:       "viewer@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}
	channel, err := store.CreateChannel(creator.ID, "Main Stage", "", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	if err := store.FollowChannel(viewer.ID, channel.ID); err != nil {
		t.Fatalf("FollowChannel: %v", err)
	}
	if _, err := store.CreateChatMessage(channel.ID, viewer.ID, "Hello world"); err != nil {
		t.Fatalf("CreateChatMessage: %v", err)
	}
	if _, err := store.CreateChatMessage(channel.ID, viewer.ID, "Another message"); err != nil {
		t.Fatalf("CreateChatMessage second: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/analytics/overview", nil)
	req = withUser(req, admin)
	rec := httptest.NewRecorder()
	handler.AnalyticsOverview(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected analytics status 200, got %d", rec.Code)
	}
	var payload analyticsOverviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode analytics payload: %v", err)
	}
	if payload.Summary == nil {
		t.Fatal("expected analytics summary")
	}
	if payload.Summary.ChatMessages < 2 {
		t.Fatalf("expected chat messages >= 2, got %d", payload.Summary.ChatMessages)
	}
	if len(payload.PerChannel) != 1 {
		t.Fatalf("expected single channel entry, got %d", len(payload.PerChannel))
	}
	entry := payload.PerChannel[0]
	if entry.ChannelID != channel.ID {
		t.Fatalf("expected channel id %s, got %s", channel.ID, entry.ChannelID)
	}
	if entry.Followers != 1 {
		t.Fatalf("expected followers 1, got %d", entry.Followers)
	}
	if entry.ChatMessages < 2 {
		t.Fatalf("expected channel chat messages >= 2, got %d", entry.ChatMessages)
	}
}

func TestAnalyticsOverviewLiveStateFallback(t *testing.T) {
	handler, store := newTestHandler(t)

	originalMetrics := metrics.Default()
	metrics.SetDefault(metrics.New())
	t.Cleanup(func() { metrics.SetDefault(originalMetrics) })

	admin, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Admin",
		Email:       "admin@example.com",
		Roles:       []string{"admin"},
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}
	liveOwner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Live Owner",
		Email:       "live@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser liveOwner: %v", err)
	}
	startingOwner, err := store.CreateUser(storage.CreateUserParams{
		DisplayName: "Starting Owner",
		Email:       "starting@example.com",
	})
	if err != nil {
		t.Fatalf("CreateUser startingOwner: %v", err)
	}
	viewerOne, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer One", Email: "viewer1@example.com"})
	if err != nil {
		t.Fatalf("CreateUser viewerOne: %v", err)
	}
	viewerTwo, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer Two", Email: "viewer2@example.com"})
	if err != nil {
		t.Fatalf("CreateUser viewerTwo: %v", err)
	}

	liveChannel, err := store.CreateChannel(liveOwner.ID, "Live Stage", "", nil)
	if err != nil {
		t.Fatalf("CreateChannel live: %v", err)
	}
	startingChannel, err := store.CreateChannel(startingOwner.ID, "Starting Soon", "", nil)
	if err != nil {
		t.Fatalf("CreateChannel starting: %v", err)
	}

	liveState := "live"
	if _, err := store.UpdateChannel(liveChannel.ID, storage.ChannelUpdate{LiveState: &liveState}); err != nil {
		t.Fatalf("UpdateChannel live state: %v", err)
	}
	startingState := "starting"
	if _, err := store.UpdateChannel(startingChannel.ID, storage.ChannelUpdate{LiveState: &startingState}); err != nil {
		t.Fatalf("UpdateChannel starting state: %v", err)
	}

	if err := store.FollowChannel(viewerOne.ID, liveChannel.ID); err != nil {
		t.Fatalf("FollowChannel viewerOne live: %v", err)
	}
	if err := store.FollowChannel(viewerTwo.ID, liveChannel.ID); err != nil {
		t.Fatalf("FollowChannel viewerTwo live: %v", err)
	}
	if err := store.FollowChannel(viewerTwo.ID, startingChannel.ID); err != nil {
		t.Fatalf("FollowChannel viewerTwo starting: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/analytics/overview", nil)
	req = withUser(req, admin)
	rec := httptest.NewRecorder()
	handler.AnalyticsOverview(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected analytics status 200, got %d", rec.Code)
	}

	var payload analyticsOverviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode analytics payload: %v", err)
	}
	if payload.Summary == nil {
		t.Fatal("expected analytics summary")
	}
	if payload.Summary.StreamsLive != 2 {
		t.Fatalf("expected streamsLive fallback count 2, got %d", payload.Summary.StreamsLive)
	}
	if len(payload.PerChannel) != 2 {
		t.Fatalf("expected two channel entries, got %d", len(payload.PerChannel))
	}
	if payload.PerChannel[0].ChannelID != liveChannel.ID {
		t.Fatalf("expected live channel first, got %s", payload.PerChannel[0].ChannelID)
	}
	if payload.PerChannel[1].ChannelID != startingChannel.ID {
		t.Fatalf("expected starting channel second, got %s", payload.PerChannel[1].ChannelID)
	}
}

func TestSRSHookStopsStreamAndRecordsPeak(t *testing.T) {
	handler, store := newTestHandler(t)
	handler.SRSHookToken = "secret"

	owner, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Demo", "gaming", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	if _, err := store.StartStream(channel.ID, []string{"720p"}); err != nil {
		t.Fatalf("StartStream: %v", err)
	}

	playPayload := srsHookRequest{Action: "on_play", Stream: channel.StreamKey}
	playBody, _ := json.Marshal(playPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/srs-hook?token=secret", bytes.NewReader(playBody))
	rec := httptest.NewRecorder()
	handler.SRSHook(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected play status 200, got %d", rec.Code)
	}

	var playResp map[string]int
	if err := json.Unmarshal(rec.Body.Bytes(), &playResp); err != nil {
		t.Fatalf("decode play response: %v", err)
	}
	if playResp["currentViewers"] != 1 {
		t.Fatalf("expected 1 current viewer, got %d", playResp["currentViewers"])
	}

	rec = httptest.NewRecorder()
	handler.SRSHook(rec, httptest.NewRequest(http.MethodPost, "/api/ingest/srs-hook?token=secret", bytes.NewReader(playBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected second play status 200, got %d", rec.Code)
	}

	stopPayload := srsHookRequest{Action: "stop", Stream: channel.StreamKey}
	stopBody, _ := json.Marshal(stopPayload)
	rec = httptest.NewRecorder()
	handler.SRSHook(rec, httptest.NewRequest(http.MethodPost, "/api/ingest/srs-hook?token=secret", bytes.NewReader(stopBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected stop status 200, got %d", rec.Code)
	}
	var stopResp map[string]int
	if err := json.Unmarshal(rec.Body.Bytes(), &stopResp); err != nil {
		t.Fatalf("decode stop response: %v", err)
	}
	if stopResp["currentViewers"] != 1 {
		t.Fatalf("expected 1 current viewer after stop, got %d", stopResp["currentViewers"])
	}

	unpublishPayload := srsHookRequest{Action: "on_unpublish", Stream: channel.StreamKey}
	unpublishBody, _ := json.Marshal(unpublishPayload)
	rec = httptest.NewRecorder()
	handler.SRSHook(rec, httptest.NewRequest(http.MethodPost, "/api/ingest/srs-hook?token=secret", bytes.NewReader(unpublishBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected unpublish status 200, got %d", rec.Code)
	}

	var session sessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if session.PeakConcurrent != 2 {
		t.Fatalf("expected peak concurrent 2, got %d", session.PeakConcurrent)
	}
	if session.EndedAt == nil {
		t.Fatal("expected session endedAt to be set")
	}
	if _, live := store.CurrentStreamSession(channel.ID); live {
		t.Fatal("expected stream session to be cleared")
	}
}

func TestSRSHookRejectsInvalidToken(t *testing.T) {
	handler, store := newTestHandler(t)
	handler.SRSHookToken = "secret"

	owner, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	channel, err := store.CreateChannel(owner.ID, "Demo", "gaming", nil)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	if _, err := store.StartStream(channel.ID, []string{"720p"}); err != nil {
		t.Fatalf("StartStream: %v", err)
	}

	payload := srsHookRequest{Action: "on_unpublish", Stream: channel.StreamKey}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/srs-hook?token=wrong", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.SRSHook(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", rec.Code)
	}
	if _, live := store.CurrentStreamSession(channel.ID); !live {
		t.Fatal("expected stream session to remain active")
	}
}

func TestSRSHookRejectsUnknownStream(t *testing.T) {
	handler, _ := newTestHandler(t)
	handler.SRSHookToken = "secret"

	payload := srsHookRequest{Action: "on_publish", Stream: "missing-key"}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/srs-hook?token=secret", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	handler.SRSHook(rec, req)

	if strings.Contains(rec.Body.String(), payload.Stream) {
		t.Error("rejected key reflected in response")
	}
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected status 404, got %d", rec.Code)
	}
}

func stringPtr(s string) *string {
	return &s
}

func TestDirectoryResponseUsesBulkUserProfileLookups(t *testing.T) {
	handler, store := newTestHandler(t)

	creatorOne, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator One", Email: "creator1@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create creator one: %v", err)
	}
	creatorTwo, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Creator Two", Email: "creator2@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create creator two: %v", err)
	}
	viewer, err := store.CreateUser(storage.CreateUserParams{DisplayName: "Viewer", Email: "viewer@example.com"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}

	first, err := store.CreateChannel(creatorOne.ID, "Channel One", "music", []string{"dj"})
	if err != nil {
		t.Fatalf("create first channel: %v", err)
	}
	second, err := store.CreateChannel(creatorTwo.ID, "Channel Two", "tech", []string{"go"})
	if err != nil {
		t.Fatalf("create second channel: %v", err)
	}

	if _, err := store.UpsertProfile(creatorOne.ID, storage.ProfileUpdate{Bio: stringPtr("first bio")}); err != nil {
		t.Fatalf("upsert first profile: %v", err)
	}
	if err := store.FollowChannel(viewer.ID, first.ID); err != nil {
		t.Fatalf("viewer follow first: %v", err)
	}

	baselineReq := httptest.NewRequest(http.MethodGet, "/api/directory/recommended", nil)
	baselineRec := httptest.NewRecorder()
	handler.DirectoryRecommended(baselineRec, baselineReq)
	if baselineRec.Code != http.StatusOK {
		t.Fatalf("expected baseline status 200, got %d", baselineRec.Code)
	}

	var baselineResp directoryResponse
	if err := json.Unmarshal(baselineRec.Body.Bytes(), &baselineResp); err != nil {
		t.Fatalf("decode baseline response: %v", err)
	}
	baselineResp.GeneratedAt = ""

	countingService := newCountingChannelsService(handler.ChannelsService)
	handler.ChannelsService = countingService

	req := httptest.NewRequest(http.MethodGet, "/api/directory/recommended", nil)
	rec := httptest.NewRecorder()
	handler.DirectoryRecommended(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var gotResp directoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &gotResp); err != nil {
		t.Fatalf("decode optimized response: %v", err)
	}
	gotResp.GeneratedAt = ""

	if !reflect.DeepEqual(gotResp, baselineResp) {
		t.Fatalf("expected optimized directory response to match baseline\nwant: %+v\ngot: %+v", baselineResp, gotResp)
	}

	if calls := countingService.ListUsersCalls(); calls != 1 {
		t.Fatalf("expected ListUsers called once, got %d", calls)
	}
	if calls := countingService.ListProfilesCalls(); calls != 1 {
		t.Fatalf("expected ListProfiles called once, got %d", calls)
	}
	if calls := countingService.GetUserCalls(); calls != 0 {
		t.Fatalf("expected GetUser not called in response builder, got %d", calls)
	}
	if calls := countingService.GetProfileCalls(); calls != 0 {
		t.Fatalf("expected GetProfile not called in response builder, got %d", calls)
	}

	_ = second
}
