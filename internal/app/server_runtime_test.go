package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"bitriver-live/internal/auth"
	"bitriver-live/internal/chat"
	"bitriver-live/internal/domain"
	"bitriver-live/internal/ingest"
	"bitriver-live/internal/observability/tracing"
	"bitriver-live/internal/server"
	"bitriver-live/internal/storage"
)

type testRepo struct {
	storage.Repository
	closeCalls int
}

func (r *testRepo) Close(context.Context) error {
	r.closeCalls++
	return nil
}

type testSessionStore struct{ closeCalls int }

func (s *testSessionStore) Save(string, string, time.Time, time.Time) error { return nil }
func (s *testSessionStore) Get(string) (auth.SessionRecord, bool, error) {
	return auth.SessionRecord{}, false, nil
}
func (s *testSessionStore) DeleteOthers(string, string) error       { return nil }
func (s *testSessionStore) Refresh(string, time.Time) (bool, error) { return true, nil }
func (s *testSessionStore) Delete(string) error                     { return nil }
func (s *testSessionStore) PurgeExpired(time.Time) error            { return nil }
func (s *testSessionStore) Close(context.Context) error {
	s.closeCalls++
	return nil
}

type testMFAStore struct{ closeCalls int }

func (s *testMFAStore) Save(string, string, time.Time) error { return nil }
func (s *testMFAStore) Get(string) (auth.MFAChallengeRecord, bool, error) {
	return auth.MFAChallengeRecord{}, false, nil
}
func (s *testMFAStore) Delete(string) error          { return nil }
func (s *testMFAStore) PurgeExpired(time.Time) error { return nil }
func (s *testMFAStore) Close(context.Context) error {
	s.closeCalls++
	return nil
}

func testServerRuntimeInput() ServerRuntimeInput {
	return ServerRuntimeInput{
		Logger:                 slog.New(slog.NewTextHandler(io.Discard, nil)),
		SessionStoreDriverFlag: "postgres",
		SessionTTL:             time.Hour,
		TracingProvider:        &tracing.Provider{},
	}
}

func TestLoadIngestConfigCarriesOMEAccessToken(t *testing.T) {
	t.Setenv("BITRIVER_SRS_API", "http://srs:1985")
	t.Setenv("BITRIVER_SRS_TOKEN", "srs-token")
	t.Setenv("BITRIVER_OME_API", "http://ome:8081")
	t.Setenv("BITRIVER_OME_PUBLIC_LLHLS_BASE_URL", "https://stream.example.com/live")
	t.Setenv("BITRIVER_OME_API_TOKEN", "api-token")
	t.Setenv("BITRIVER_OME_HEALTHCHECK_TOKEN", "rendered-token")
	t.Setenv("BITRIVER_OME_USERNAME", "legacy-user")
	t.Setenv("BITRIVER_OME_PASSWORD", "legacy-pass")
	t.Setenv("BITRIVER_TRANSCODER_API", "http://transcoder:9000")
	t.Setenv("BITRIVER_TRANSCODER_TOKEN", "transcoder-token")

	cfg, err := LoadIngestConfig(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("LoadIngestConfig: %v", err)
	}
	if cfg.OMEAccessToken != "rendered-token" {
		t.Fatalf("expected rendered OME token to be carried into runtime config, got %q", cfg.OMEAccessToken)
	}
	if cfg.OMEPlaybackBaseURL != "https://stream.example.com/live" {
		t.Fatalf("expected public OME LL-HLS base to be carried into runtime config, got %q", cfg.OMEPlaybackBaseURL)
	}
}

func TestViewerMediaOriginsNormalizesAndDeduplicatesPublicHTTPOrigins(t *testing.T) {
	origins := viewerMediaOrigins(
		"https://stream.example.com/live",
		"http://media.example.com:9080/hls",
		"https://stream.example.com/other",
		"https://user:secret@example.com/private",
		"rtmp://stream.example.com/live",
	)
	want := []string{"https://stream.example.com", "http://media.example.com:9080"}
	if len(origins) != len(want) {
		t.Fatalf("expected %v, got %v", want, origins)
	}
	for i := range want {
		if origins[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, origins)
		}
	}
}

func TestNewServerRuntimeClosesStoreAndSessionOnMFAStoreFailure(t *testing.T) {
	origRepo := newPostgresRepository
	origSession := newPostgresSessionStore
	origMFA := newPostgresMFAChallengeStore
	origQueue := chatQueueFactory
	t.Cleanup(func() {
		newPostgresRepository = origRepo
		newPostgresSessionStore = origSession
		newPostgresMFAChallengeStore = origMFA
		chatQueueFactory = origQueue
	})

	repo := &testRepo{}
	session := &testSessionStore{}
	mfaErr := errors.New("mfa init boom")
	queueCalls := 0

	newPostgresRepository = func(string, ...storage.Option) (storage.Repository, error) { return repo, nil }
	newPostgresSessionStore = func(string, ...auth.PostgresSessionStoreOption) (closeableSessionStore, error) {
		return session, nil
	}
	newPostgresMFAChallengeStore = func(string, ...auth.PostgresMFAChallengeStoreOption) (closeableMFAStore, error) {
		return nil, mfaErr
	}
	chatQueueFactory = func(string, chat.RedisQueueConfig, *slog.Logger) (chat.Queue, error) {
		queueCalls++
		return nil, nil
	}

	_, err := NewServerRuntime(testServerRuntimeInput())
	if err == nil {
		t.Fatal("expected constructor error")
	}
	if !strings.Contains(err.Error(), "initialise mfa challenge store") {
		t.Fatalf("expected stage context in error, got %q", err)
	}
	if !errors.Is(err, mfaErr) {
		t.Fatalf("expected wrapped mfa error, got %v", err)
	}
	if repo.closeCalls != 1 {
		t.Fatalf("expected repo close once, got %d", repo.closeCalls)
	}
	if session.closeCalls != 1 {
		t.Fatalf("expected session close once, got %d", session.closeCalls)
	}
	if queueCalls != 0 {
		t.Fatalf("expected chat queue creation to be skipped, got %d calls", queueCalls)
	}
}

func TestNewServerRuntimeClosesCreatedStoresOnChatQueueFailure(t *testing.T) {
	origRepo := newPostgresRepository
	origSession := newPostgresSessionStore
	origMFA := newPostgresMFAChallengeStore
	origQueue := chatQueueFactory
	t.Cleanup(func() {
		newPostgresRepository = origRepo
		newPostgresSessionStore = origSession
		newPostgresMFAChallengeStore = origMFA
		chatQueueFactory = origQueue
	})

	repo := &testRepo{}
	session := &testSessionStore{}
	mfa := &testMFAStore{}
	queueErr := errors.New("queue init boom")

	newPostgresRepository = func(string, ...storage.Option) (storage.Repository, error) { return repo, nil }
	newPostgresSessionStore = func(string, ...auth.PostgresSessionStoreOption) (closeableSessionStore, error) {
		return session, nil
	}
	newPostgresMFAChallengeStore = func(string, ...auth.PostgresMFAChallengeStoreOption) (closeableMFAStore, error) {
		return mfa, nil
	}
	chatQueueFactory = func(string, chat.RedisQueueConfig, *slog.Logger) (chat.Queue, error) {
		return nil, queueErr
	}

	_, err := NewServerRuntime(testServerRuntimeInput())
	if err == nil {
		t.Fatal("expected constructor error")
	}
	if !strings.Contains(err.Error(), "initialise chat queue") {
		t.Fatalf("expected stage context in error, got %q", err)
	}
	if !errors.Is(err, queueErr) {
		t.Fatalf("expected wrapped queue error, got %v", err)
	}
	if repo.closeCalls != 1 {
		t.Fatalf("expected repo close once, got %d", repo.closeCalls)
	}
	if session.closeCalls != 1 {
		t.Fatalf("expected session close once, got %d", session.closeCalls)
	}
	if mfa.closeCalls != 1 {
		t.Fatalf("expected mfa close once, got %d", mfa.closeCalls)
	}
}

type workerRepo struct {
	testRepo
	recoveryScans int
}

func (*workerRepo) ChatRestrictions() chat.RestrictionsSnapshot {
	return chat.RestrictionsSnapshot{}
}

func (r *workerRepo) ListChannels(string, string) []domain.Channel {
	r.recoveryScans++
	return nil
}

type workerQueue struct {
	chat.Queue
	subscriptions int
}

func (q *workerQueue) Subscribe() chat.Subscription {
	q.subscriptions++
	return q.Queue.Subscribe()
}

func TestServerRuntimeStartsWorkersOnlyAfterHTTPValidation(t *testing.T) {
	origRepo, origQueue := newPostgresRepository, chatQueueFactory
	t.Cleanup(func() { newPostgresRepository, chatQueueFactory = origRepo, origQueue })
	for _, tc := range []struct {
		name       string
		reject     bool
		wantStarts int
	}{
		{"invalid login protection", true, 0},
		{"valid configuration", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Wait for startup work without sleeping. The bubble also fails if
			// workers remain blocked after rejection or normal shutdown.
			synctest.Test(t, func(t *testing.T) {
				repo := &workerRepo{}
				queue := &workerQueue{Queue: chat.NewMemoryQueue(1)}
				newPostgresRepository = func(string, ...storage.Option) (storage.Repository, error) { return repo, nil }
				chatQueueFactory = func(string, chat.RedisQueueConfig, *slog.Logger) (chat.Queue, error) { return queue, nil }
				in := testServerRuntimeInput()
				in.SessionStoreDriverFlag = "memory"
				in.RequireLoginProtection = tc.reject
				in.IngestEnabled = true
				in.IngestConfig = ingest.Config{
					SRSBaseURL: "http://srs.invalid", SRSToken: "fixture",
					OMEBaseURL: "http://ome.invalid", OMEAccessToken: "fixture",
					OMEPlaybackBaseURL: "https://media.invalid/live",
					JobBaseURL:         "http://jobs.invalid", JobToken: "fixture",
					LadderProfiles:  []ingest.Rendition{{Name: "720p", Bitrate: 2000}},
					MaxBootAttempts: 1, HTTPMaxAttempts: 1, HealthTimeout: time.Second,
				}
				rt, err := NewServerRuntime(in)
				synctest.Wait()
				if rt != nil {
					rt.Shutdown(context.Background())
				}
				if tc.reject {
					if rt != nil || err == nil || !strings.Contains(err.Error(), "login rate limiting required") {
						t.Fatalf("expected HTTP setup rejection, got runtime=%t err=%v", rt != nil, err)
					}
				} else if rt == nil || err != nil {
					t.Fatalf("expected successful initialization, got %v", err)
				}
				if queue.subscriptions != tc.wantStarts || repo.recoveryScans != tc.wantStarts || repo.closeCalls != 1 {
					t.Errorf("chat subscriptions=%d upload scans=%d closes=%d, want %d starts each and one close",
						queue.subscriptions, repo.recoveryScans, repo.closeCalls, tc.wantStarts)
				}
			})
		})
	}
}

type testErrorRepo struct {
	storage.Repository
	closeErr error
	onClose  func()
}

func (r *testErrorRepo) Close(context.Context) error {
	if r.onClose != nil {
		r.onClose()
	}
	return r.closeErr
}

func TestServerRuntimeShutdownLogsCloseWarningsAndContinues(t *testing.T) {
	ctx := context.Background()
	var logOutput bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logOutput, nil))

	storeErr := errors.New("store close failed")
	sessionErr := errors.New("session close failed")
	mfaErr := errors.New("mfa close failed")

	closeOrder := make([]string, 0, 3)
	runtime := &ServerRuntime{
		server: &server.Server{},
		logger: logger,
		store: &testErrorRepo{
			closeErr: storeErr,
			onClose: func() {
				closeOrder = append(closeOrder, "store")
			},
		},
		sessionCloser: func(context.Context) error {
			closeOrder = append(closeOrder, "session_store")
			return sessionErr
		},
		mfaCloser: func(context.Context) error {
			closeOrder = append(closeOrder, "mfa_store")
			return mfaErr
		},
	}

	runtime.Shutdown(ctx)

	if got, want := strings.Join(closeOrder, ","), "store,session_store,mfa_store"; got != want {
		t.Fatalf("expected close order %q, got %q", want, got)
	}

	logs := logOutput.String()
	if !strings.Contains(logs, "failed to close store") || !strings.Contains(logs, "component=store") || !strings.Contains(logs, storeErr.Error()) {
		t.Fatalf("expected store warning log, got %q", logs)
	}
	if !strings.Contains(logs, "failed to close session store") || !strings.Contains(logs, "component=session_store") || !strings.Contains(logs, sessionErr.Error()) {
		t.Fatalf("expected session warning log, got %q", logs)
	}
	if !strings.Contains(logs, "failed to close mfa store") || !strings.Contains(logs, "component=mfa_store") || !strings.Contains(logs, mfaErr.Error()) {
		t.Fatalf("expected mfa warning log, got %q", logs)
	}
}
