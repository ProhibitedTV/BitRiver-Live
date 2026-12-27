//go:build postgres

package storage_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
	"unsafe"

	"bitriver-live/internal/auth"
	"bitriver-live/internal/chat"
	"bitriver-live/internal/domain"
	"bitriver-live/internal/ingest"
	"bitriver-live/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// postgresRepositoryFactory opens a Postgres-backed repository for integration
// scenarios, applying migrations and ensuring tables are truncated between
// tests. The factory requires BITRIVER_TEST_POSTGRES_DSN to point at a clean
// database dedicated to automated runs.
func postgresRepositoryFactory(t *testing.T, opts ...storage.Option) (storage.Repository, func(), error) {
	t.Helper()
	if strings.Contains(strings.ToLower(pgx.ErrNoRows.Error()), "stub") {
		t.Skip("pgx stubbed; postgres support unavailable")
	}
	dsn := os.Getenv("BITRIVER_TEST_POSTGRES_DSN")
	if strings.TrimSpace(dsn) == "" {
		t.Fatalf("BITRIVER_TEST_POSTGRES_DSN not set; set it to a prepared database or run scripts/test-postgres.sh to provision one via Docker")
	}

	ctx := context.Background()
	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse postgres config: %v", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("open postgres pool: %v", err)
	}

	applyPostgresMigrations(t, ctx, pool)
	if err := truncatePostgresTables(ctx, pool); err != nil {
		pool.Close()
		t.Fatalf("truncate tables: %v", err)
	}

	defaults := []storage.Option{storage.WithIngestController(ingest.NoopController{}), storage.WithIngestRetries(1, 0)}
	opts = append(defaults, opts...)
	repo, err := storage.NewPostgresRepository(dsn, opts...)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}

	t.Cleanup(func() { pool.Close() })
	t.Cleanup(func() {
		if err := truncatePostgresTables(context.Background(), pool); err != nil {
			t.Fatalf("truncate tables: %v", err)
		}
	})
	t.Cleanup(func() {
		switch closer := repo.(type) {
		case interface{ Close(context.Context) error }:
			if err := closer.Close(context.Background()); err != nil {
				t.Fatalf("close repository: %v", err)
			}
		case interface{ Close() error }:
			if err := closer.Close(); err != nil {
				t.Fatalf("close repository: %v", err)
			}
		}
	})

	return repo, nil, nil
}

func postgresPoolFromRepository(t *testing.T, repo storage.Repository) *pgxpool.Pool {
	t.Helper()
	val := reflect.ValueOf(repo)
	if val.Kind() != reflect.Pointer {
		t.Fatalf("expected repository pointer, got %T", repo)
	}
	elem := val.Elem()
	field := elem.FieldByName("pool")
	if !field.IsValid() {
		t.Fatal("postgres repository pool field missing")
	}
	if field.IsNil() {
		t.Fatal("postgres repository pool is nil")
	}
	return (*pgxpool.Pool)(unsafe.Pointer(field.UnsafePointer()))
}

func openPostgresRepository(t *testing.T) storage.Repository {
	t.Helper()
	repo, _, err := postgresRepositoryFactory(t)
	if errors.Is(err, storage.ErrPostgresUnavailable) {
		t.Skip("postgres repository unavailable in this build")
	}
	if err != nil {
		t.Fatalf("failed to open postgres repository: %v", err)
	}
	if repo == nil {
		t.Fatal("expected postgres repository instance")
	}
	return repo
}

func TestPostgresRepositoryConnection(t *testing.T) {
	repo, _, err := postgresRepositoryFactory(t)
	if errors.Is(err, storage.ErrPostgresUnavailable) {
		t.Skip("postgres repository unavailable in this build")
	}
	if err != nil {
		t.Fatalf("failed to open postgres repository: %v", err)
	}
	if repo == nil {
		t.Fatalf("expected postgres repository instance")
	}
}

func TestPostgresUserLifecycle(t *testing.T) {
	storage.RunRepositoryUserLifecycle(t, postgresRepositoryFactory)
}

func TestPostgresChatRestrictionsLifecycle(t *testing.T) {
	storage.RunRepositoryChatRestrictionsLifecycle(t, postgresRepositoryFactory)
}

func TestPostgresChatReportsLifecycle(t *testing.T) {
	storage.RunRepositoryChatReportsLifecycle(t, postgresRepositoryFactory)
	storage.RunRepositoryAppealsLifecycle(t, postgresRepositoryFactory)
}

func TestPostgresChatRetention(t *testing.T) {
	storage.RunRepositoryChatRetention(t, postgresRepositoryFactory)
}

func TestPostgresChannelSearch(t *testing.T) {
	storage.RunRepositoryChannelSearch(t, postgresRepositoryFactory)
}

func TestPostgresSetUserPassword(t *testing.T) {
	repo := openPostgresRepository(t)

	email := "admin@example.com"
	original := "initialP@ss"
	user, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "Admin", Email: email, Password: original})
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}

	if _, err := repo.AuthenticateUser(email, original); err != nil {
		t.Fatalf("authenticate original password: %v", err)
	}

	updated, err := repo.SetUserPassword(user.ID, "Sup3rSecret!")
	if err != nil {
		t.Fatalf("set user password: %v", err)
	}
	if updated.PasswordHash == "" {
		t.Fatalf("expected password hash to be set")
	}

	if _, err := repo.AuthenticateUser(email, original); !errors.Is(err, storage.ErrInvalidCredentials) {
		t.Fatalf("expected invalid credentials for old password, got %v", err)
	}
	if _, err := repo.AuthenticateUser(email, "Sup3rSecret!"); err != nil {
		t.Fatalf("authenticate with new password: %v", err)
	}
}

func TestPostgresChatMessageLifecycle(t *testing.T) {
	repo := openPostgresRepository(t)

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	message, err := repo.CreateChatMessage(channel.ID, owner.ID, "hello world")
	if err != nil {
		t.Fatalf("create chat message: %v", err)
	}
	if message.ID == "" {
		t.Fatalf("expected message id to be set")
	}

	history, err := repo.ListChatMessages(channel.ID, 0)
	if err != nil {
		t.Fatalf("list chat messages: %v", err)
	}
	if len(history) != 1 || history[0].ID != message.ID {
		t.Fatalf("expected stored message in history, got %+v", history)
	}
	if author := history[0].Author; author == nil || author.DisplayName != owner.DisplayName || !reflect.DeepEqual(author.Roles, owner.Roles) {
		t.Fatal("chat history missing author metadata")
	}

	if removed, err := repo.DeleteChatMessage(channel.ID, message.ID); err != nil || !removed {
		t.Fatalf("delete chat message: %v", err)
	}
	if removed, err := repo.DeleteChatMessage(channel.ID, message.ID); err == nil || removed {
		t.Fatal("missing message must not cause a second removal")
	}
	history, err = repo.ListChatMessages(channel.ID, 0)
	if err != nil {
		t.Fatalf("list chat messages after delete: %v", err)
	}
	if len(history) != 0 {
		t.Fatalf("expected empty history after deletion, got %d", len(history))
	}
}

func TestPostgresMFAOneCommit(t *testing.T) {
	storage.RunMFAOneCommit(t, openPostgresRepository(t))
}

func TestPostgresMFASessionRevocation(t *testing.T) {
	openPostgresRepository(t)
	store, err := auth.NewPostgresSessionStore(os.Getenv("BITRIVER_TEST_POSTGRES_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close(context.Background()) })
	manager := auth.NewSessionManager(time.Hour, auth.WithStore(store), auth.WithIdleTimeout(time.Minute))
	create := func(userID string) string {
		token, _, err := manager.Create(userID)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	current, other, unrelated := create("member"), create("member"), create("unrelated")
	if err := manager.RevokeOthers("member", current); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.Refresh(other, time.Now().Add(time.Minute)); err != nil || ok {
		t.Fatal("stale refresh must not recreate a revoked session", err)
	}
	for token, want := range map[string]bool{current: true, other: false, unrelated: true} {
		if _, _, ok, err := manager.Validate(token); err != nil || ok != want {
			t.Fatal("unexpected session state after revocation", err)
		}
	}
	if err := manager.RevokeOthers("member", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := manager.Validate(current); err != nil || ok {
		t.Fatal("enrollment must revoke all prior sessions", err)
	}
}

func TestPostgresOAuthLinking(t *testing.T) {
	storage.RunRepositoryOAuthLinking(t, postgresRepositoryFactory)

	repo := openPostgresRepository(t)

	provider := "example"
	subject := "null-password"

	created, err := repo.AuthenticateOAuth(storage.OAuthLoginParams{
		EmailVerified: true,
		Provider:      provider,
		Subject:       subject,
		Email:         "null-password@example.com",
		DisplayName:   "Null Password",
	})
	if err != nil {
		t.Fatalf("create oauth user without password: %v", err)
	}
	if created.PasswordHash != "" {
		t.Fatalf("expected new oauth user to have empty password hash, got %q", created.PasswordHash)
	}

	loaded, err := repo.AuthenticateOAuth(storage.OAuthLoginParams{Provider: provider, Subject: subject})
	if err != nil {
		t.Fatalf("reload oauth user without password: %v", err)
	}
	if loaded.ID != created.ID {
		t.Fatalf("expected oauth login to return existing user %q, got %q", created.ID, loaded.ID)
	}
	if loaded.PasswordHash != "" {
		t.Fatalf("expected oauth-loaded user to have empty password hash, got %q", loaded.PasswordHash)
	}
}

func TestPostgresChatMessageHistoryPaging(t *testing.T) {
	repo := openPostgresRepository(t)

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	msg1, err := repo.CreateChatMessage(channel.ID, owner.ID, "first")
	if err != nil {
		t.Fatalf("create chat message #1: %v", err)
	}
	msg2, err := repo.CreateChatMessage(channel.ID, owner.ID, "second")
	if err != nil {
		t.Fatalf("create chat message #2: %v", err)
	}
	msg3, err := repo.CreateChatMessage(channel.ID, owner.ID, "third")
	if err != nil {
		t.Fatalf("create chat message #3: %v", err)
	}

	history, err := repo.ListChatMessages(channel.ID, 0)
	if err != nil {
		t.Fatalf("list chat messages: %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(history))
	}
	if history[0].ID != msg3.ID || history[1].ID != msg2.ID || history[2].ID != msg1.ID {
		t.Fatalf("unexpected message ordering: %v", history)
	}

	paged, err := repo.ListChatMessages(channel.ID, 2)
	if err != nil {
		t.Fatalf("list chat messages with limit: %v", err)
	}
	if len(paged) != 2 || paged[0].ID != msg3.ID || paged[1].ID != msg2.ID {
		t.Fatalf("unexpected paged results: %v", paged)
	}
}

func TestPostgresBitcoinDonationAddress(t *testing.T) {
	repo, cleanup, err := postgresRepositoryFactory(t)
	if errors.Is(err, storage.ErrPostgresUnavailable) {
		t.Skip("postgres repository unavailable in this build")
	}
	if err != nil {
		t.Fatal(err)
	}
	if cleanup != nil {
		defer cleanup()
	}
	user, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "Creator", Email: "donations@example.com", Password: "initial"})
	if err != nil {
		t.Fatal(err)
	}
	addresses := []domain.CryptoAddress{{Currency: "btc", Address: "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4"}}
	if _, err := repo.UpsertProfile(user.ID, storage.ProfileUpdate{DonationAddresses: &addresses}); err != nil {
		t.Fatal(err)
	}
	invalid := []domain.CryptoAddress{{Currency: "btc", Address: "bitcoin:" + addresses[0].Address}}
	if _, err := repo.UpsertProfile(user.ID, storage.ProfileUpdate{DonationAddresses: &invalid}); err == nil {
		t.Fatal("unexpected payment URI")
	}
	profile, ok := repo.GetProfile(user.ID)
	if !ok || len(profile.DonationAddresses) != 1 || profile.DonationAddresses[0].Address != addresses[0].Address || profile.DonationAddresses[0].Currency != "BTC" {
		t.Fatal("saved receiving address changed")
	}
}

func TestPostgresProfileSocialLinksPersistence(t *testing.T) {
	repo, cleanup, err := postgresRepositoryFactory(t)
	if errors.Is(err, storage.ErrPostgresUnavailable) {
		t.Skip("postgres repository unavailable in this build")
	}
	if err != nil {
		t.Fatalf("failed to open postgres repository: %v", err)
	}
	if cleanup != nil {
		defer cleanup()
	}

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Password: "initial"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}

	socialLinks := []domain.SocialLink{
		{Platform: " Twitch ", URL: " https://twitch.example.com/creator \t"},
		{Platform: "Twitter", URL: "https://twitter.com/creator"},
	}
	profile, err := repo.UpsertProfile(owner.ID, storage.ProfileUpdate{SocialLinks: &socialLinks})
	if err != nil {
		t.Fatalf("upsert profile: %v", err)
	}

	expected := []domain.SocialLink{
		{Platform: "Twitch", URL: "https://twitch.example.com/creator"},
		{Platform: "Twitter", URL: "https://twitter.com/creator"},
	}
	if !reflect.DeepEqual(profile.SocialLinks, expected) {
		t.Fatalf("expected normalized social links, got %+v", profile.SocialLinks)
	}

	reloaded, ok := repo.GetProfile(owner.ID)
	if !ok {
		t.Fatalf("expected profile for %s", owner.ID)
	}
	if !reflect.DeepEqual(reloaded.SocialLinks, expected) {
		t.Fatalf("expected persisted social links, got %+v", reloaded.SocialLinks)
	}

	pool := postgresPoolFromRepository(t, repo)
	var stored []byte
	if err := pool.QueryRow(context.Background(), "SELECT social_links FROM profiles WHERE user_id = $1", owner.ID).Scan(&stored); err != nil {
		t.Fatalf("load persisted social links: %v", err)
	}
	var payload []domain.SocialLink
	if err := json.Unmarshal(stored, &payload); err != nil {
		t.Fatalf("decode persisted social links: %v", err)
	}
	if !reflect.DeepEqual(payload, expected) {
		t.Fatalf("expected social links JSONB round-trip, got %+v", payload)
	}

	tooMany := make([]domain.SocialLink, 9)
	for i := range tooMany {
		tooMany[i] = domain.SocialLink{Platform: fmt.Sprintf("Link %d", i), URL: "https://example.com/profile"}
	}
	if _, err := repo.UpsertProfile(owner.ID, storage.ProfileUpdate{SocialLinks: &tooMany}); err == nil {
		t.Fatal("expected error when exceeding maximum social links")
	}

	final, ok := repo.GetProfile(owner.ID)
	if !ok {
		t.Fatalf("expected profile to remain after failed update for %s", owner.ID)
	}
	if !reflect.DeepEqual(final.SocialLinks, expected) {
		t.Fatalf("expected social links to remain unchanged after validation failure, got %+v", final.SocialLinks)
	}
}

func TestPostgresStartStreamPersistsEmptyIngestEndpoints(t *testing.T) {
	repo, cleanup, err := postgresRepositoryFactory(t)
	if errors.Is(err, storage.ErrPostgresUnavailable) {
		t.Skip("postgres repository unavailable in this build")
	}
	if err != nil {
		t.Fatalf("failed to open postgres repository: %v", err)
	}
	if cleanup != nil {
		defer cleanup()
	}

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	session, err := repo.StartStream(channel.ID, []string{"720p"})
	if err != nil {
		t.Fatalf("StartStream: %v", err)
	}
	if session.IngestEndpoints == nil {
		t.Fatal("expected ingest endpoints slice to be initialized")
	}
	if len(session.IngestEndpoints) != 0 {
		t.Fatalf("expected no ingest endpoints from noop controller, got %v", session.IngestEndpoints)
	}

	pool := postgresPoolFromRepository(t, repo)
	var stored []string
	if err := pool.QueryRow(context.Background(), "SELECT ingest_endpoints FROM stream_sessions WHERE id = $1", session.ID).Scan(&stored); err != nil {
		t.Fatalf("load persisted session: %v", err)
	}
	if stored == nil {
		t.Fatal("expected persisted ingest endpoints slice to be initialized")
	}
	if len(stored) != 0 {
		t.Fatalf("expected persisted ingest endpoints to be empty, got %v", stored)
	}

	if _, err := repo.StopStream(channel.ID, 0); err != nil {
		t.Fatalf("StopStream: %v", err)
	}
}

func TestPostgresPendingClipExportsHandleNullFields(t *testing.T) {
	repo, cleanup, err := postgresRepositoryFactory(t)
	if errors.Is(err, storage.ErrPostgresUnavailable) {
		t.Skip("postgres repository unavailable in this build")
	}
	if err != nil {
		t.Fatalf("failed to open postgres repository: %v", err)
	}
	if cleanup != nil {
		defer cleanup()
	}

	pool := postgresPoolFromRepository(t, repo)
	ctx := context.Background()
	now := time.Now().UTC()

	ownerID := "user-null-fields"
	channelID := "channel-null-fields"
	sessionID := "session-null-fields"
	recordingID := "recording-null-fields"
	clipID := "clip-null-fields"

	if _, err := pool.Exec(ctx, "INSERT INTO users (id, display_name, email, roles, created_at) VALUES ($1, $2, $3, $4, $5)", ownerID, "Owner", ownerID+"@example.com", []string{"creator"}, now); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO channels (id, owner_id, stream_key, title, live_state) VALUES ($1, $2, $3, $4, $5)", channelID, ownerID, "stream-key", "Channel", "offline"); err != nil {
		t.Fatalf("insert channel: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO stream_sessions (id, channel_id, started_at, renditions, peak_concurrent, ingest_endpoints, ingest_job_ids) VALUES ($1, $2, $3, $4, $5, $6, $7)", sessionID, channelID, now.Add(-time.Hour), []string{}, 0, []string{}, []string{}); err != nil {
		t.Fatalf("insert stream session: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO recordings (id, channel_id, session_id, title, duration_seconds, created_at, retain_until) VALUES ($1, $2, $3, $4, $5, $6, $7)", recordingID, channelID, sessionID, "Recording", 120, now.Add(-2*time.Hour), now.Add(-time.Minute)); err != nil {
		t.Fatalf("insert recording: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO clip_exports (id, recording_id, channel_id, session_id, title, start_seconds, end_seconds, status, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)", clipID, recordingID, channelID, sessionID, "Clip", 0, 30, "pending", now.Add(-time.Minute)); err != nil {
		t.Fatalf("insert clip export: %v", err)
	}

	clips, err := repo.ListClipExports(recordingID)
	if err != nil {
		t.Fatalf("ListClipExports: %v", err)
	}
	if len(clips) != 1 {
		t.Fatalf("expected 1 clip export, got %d", len(clips))
	}
	clip := clips[0]
	if clip.PlaybackURL != "" {
		t.Fatalf("expected empty playback url, got %q", clip.PlaybackURL)
	}
	if clip.StorageObject != "" {
		t.Fatalf("expected empty storage object, got %q", clip.StorageObject)
	}

	recordings, err := repo.ListRecordings(channelID, true)
	if err != nil {
		t.Fatalf("ListRecordings: %v", err)
	}
	if len(recordings) != 0 {
		t.Fatalf("expected recording to be purged, got %d entries", len(recordings))
	}

	var remainingRecordings int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM recordings").Scan(&remainingRecordings); err != nil {
		t.Fatalf("count recordings: %v", err)
	}
	if remainingRecordings != 0 {
		t.Fatalf("expected no recordings after retention purge, found %d", remainingRecordings)
	}

	var remainingClips int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM clip_exports").Scan(&remainingClips); err != nil {
		t.Fatalf("count clip exports: %v", err)
	}
	if remainingClips != 0 {
		t.Fatalf("expected no clip exports after retention purge, found %d", remainingClips)
	}
}

func TestPostgresListRecordingsSkipsObjectStorageFailures(t *testing.T) {
	repo, cleanup, err := postgresRepositoryFactory(t,
		storage.WithObjectStorage(storage.ObjectStorageConfig{
			Endpoint:       "127.0.0.1:1",
			Bucket:         "purge-failure",
			RequestTimeout: 50 * time.Millisecond,
		}),
	)
	if errors.Is(err, storage.ErrPostgresUnavailable) {
		t.Skip("postgres repository unavailable in this build")
	}
	if err != nil {
		t.Fatalf("failed to open postgres repository: %v", err)
	}
	if cleanup != nil {
		defer cleanup()
	}

	pool := postgresPoolFromRepository(t, repo)
	ctx := context.Background()
	now := time.Now().UTC()

	ownerID := "purge-owner"
	channelID := "purge-channel"
	sessionID := "purge-session"
	expiredRecordingID := "recording-expired"
	activeRecordingID := "recording-active"
	clipID := "clip-expired"

	if _, err := pool.Exec(ctx, "INSERT INTO users (id, display_name, email, roles, created_at) VALUES ($1, $2, $3, $4, $5)", ownerID, "Owner", ownerID+"@example.com", []string{"creator"}, now); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO channels (id, owner_id, stream_key, title, live_state) VALUES ($1, $2, $3, $4, $5)", channelID, ownerID, "purge-stream-key", "Retention", "offline"); err != nil {
		t.Fatalf("insert channel: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO stream_sessions (id, channel_id, started_at, renditions, peak_concurrent, ingest_endpoints, ingest_job_ids) VALUES ($1, $2, $3, $4, $5, $6, $7)", sessionID, channelID, now.Add(-2*time.Hour), []string{}, 0, []string{}, []string{}); err != nil {
		t.Fatalf("insert stream session: %v", err)
	}

	metadata := map[string]string{"object:manifest:expired": "expired/playlist.m3u8"}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO recordings (id, channel_id, session_id, title, duration_seconds, playback_base_url, metadata, created_at, retain_until) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)", expiredRecordingID, channelID, sessionID, "Expired", 120, "https://vod.example.com/expired", metadataJSON, now.Add(-time.Hour), now.Add(-time.Minute)); err != nil {
		t.Fatalf("insert expired recording: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO recordings (id, channel_id, session_id, title, duration_seconds, playback_base_url, metadata, created_at) VALUES ($1, $2, $3, $4, $5, $6, '{}'::JSONB, $7)", activeRecordingID, channelID, sessionID, "Active", 60, "https://vod.example.com/active", now); err != nil {
		t.Fatalf("insert active recording: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO clip_exports (id, recording_id, channel_id, session_id, title, start_seconds, end_seconds, status, playback_url, created_at, storage_object) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)", clipID, expiredRecordingID, channelID, sessionID, "Expired Clip", 0, 30, "complete", "https://vod.example.com/clip.mp4", now.Add(-30*time.Minute), "expired/clip.mp4"); err != nil {
		t.Fatalf("insert clip export: %v", err)
	}

	recordings, err := repo.ListRecordings(channelID, true)
	if err != nil {
		t.Fatalf("ListRecordings: %v", err)
	}

	foundActive := false
	for _, rec := range recordings {
		if rec.ID == activeRecordingID {
			foundActive = true
			break
		}
	}
	if !foundActive {
		t.Fatalf("expected to find active recording %s in results", activeRecordingID)
	}

	var remaining int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM recordings WHERE id = $1", expiredRecordingID).Scan(&remaining); err != nil {
		t.Fatalf("reload expired recording: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("expected expired recording to remain after purge failure, found %d rows", remaining)
	}
}

func TestPostgresStopStreamResetsChannelOnRecordingFailure(t *testing.T) {
	repo, cleanup, err := postgresRepositoryFactory(t,
		storage.WithObjectStorage(storage.ObjectStorageConfig{
			Endpoint:       "localhost:1",
			Bucket:         "recording-failures",
			RequestTimeout: 50 * time.Millisecond,
		}),
	)
	if errors.Is(err, storage.ErrPostgresUnavailable) {
		t.Skip("postgres repository unavailable in this build")
	}
	if err != nil {
		t.Fatalf("failed to open postgres repository: %v", err)
	}
	if cleanup != nil {
		defer cleanup()
	}

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "recording-owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Recording Failure", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	if _, err := repo.StartStream(channel.ID, []string{"720p"}); err != nil {
		t.Fatalf("StartStream: %v", err)
	}

	if _, err := repo.StopStream(channel.ID, 0); err == nil {
		t.Fatal("expected StopStream to fail when recording persistence fails")
	}

	pool := postgresPoolFromRepository(t, repo)
	var current pgtype.Text
	var liveState string
	if err := pool.QueryRow(context.Background(), "SELECT current_session_id, live_state FROM channels WHERE id = $1", channel.ID).Scan(&current, &liveState); err != nil {
		t.Fatalf("reload channel: %v", err)
	}
	if current.Valid {
		t.Fatalf("expected channel %s current session to be cleared", channel.ID)
	}
	if liveState != "offline" {
		t.Fatalf("expected channel %s to be offline after failure, got %q", channel.ID, liveState)
	}
}

func TestPostgresReadHelpersRespectAcquireTimeout(t *testing.T) {
	repo, cleanup, err := postgresRepositoryFactory(t,
		storage.WithPostgresPoolLimits(1, 1),
		storage.WithPostgresAcquireTimeout(50*time.Millisecond),
	)
	if errors.Is(err, storage.ErrPostgresUnavailable) {
		t.Skip("postgres repository unavailable in this build")
	}
	if err != nil {
		t.Fatalf("failed to open postgres repository: %v", err)
	}
	if cleanup != nil {
		defer cleanup()
	}

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner-timeout@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	target, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "target", Email: "target-timeout@example.com"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Timeout Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	msg, err := repo.CreateChatMessage(channel.ID, owner.ID, "ping")
	if err != nil {
		t.Fatalf("create chat message: %v", err)
	}
	banEvent := chat.Event{
		Type: chat.EventTypeModeration,
		Moderation: &chat.ModerationEvent{
			Action:    chat.ModerationActionBan,
			ChannelID: channel.ID,
			ActorID:   owner.ID,
			TargetID:  target.ID,
			Reason:    "timeout-check",
		},
		OccurredAt: time.Now().UTC(),
	}
	if err := repo.ApplyChatEvent(banEvent); err != nil {
		t.Fatalf("apply ban event: %v", err)
	}

	pool := postgresPoolFromRepository(t, repo)
	conn, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatalf("acquire pool connection: %v", err)
	}
	defer func() {
		if conn != nil {
			conn.Release()
		}
	}()

	deadline := 250 * time.Millisecond
	expectQuick := func(name string, fn func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			done <- fn()
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s failed: %v", name, err)
			}
		case <-time.After(deadline):
			t.Fatalf("%s did not respect acquire timeout", name)
		}
	}

	expectQuick("ListChannels", func() error {
		if channels := repo.ListChannels("", ""); channels != nil {
			return fmt.Errorf("expected nil channel list while pool is exhausted, got %d", len(channels))
		}
		return nil
	})

	expectQuick("ListChatMessages", func() error {
		_, err := repo.ListChatMessages(channel.ID, 0)
		if err == nil {
			return fmt.Errorf("expected chat message error while pool is exhausted")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("expected deadline exceeded, got %v", err)
		}
		return nil
	})

	expectQuick("ChatRestrictions", func() error {
		snapshot := repo.ChatRestrictions()
		if len(snapshot.Bans[channel.ID]) != 0 {
			return fmt.Errorf("expected no bans returned while pool is exhausted")
		}
		return nil
	})

	expectQuick("IsChatBanned", func() error {
		if repo.IsChatBanned(channel.ID, target.ID) {
			return fmt.Errorf("expected ban lookup to fail while pool is exhausted")
		}
		return nil
	})

	conn.Release()
	conn = nil

	channels := repo.ListChannels("", "")
	if len(channels) != 1 || channels[0].ID != channel.ID {
		t.Fatalf("expected channel to be listed after releasing pool connection, got %+v", channels)
	}

	history, err := repo.ListChatMessages(channel.ID, 0)
	if err != nil {
		t.Fatalf("list chat messages after releasing connection: %v", err)
	}
	if len(history) != 1 || history[0].ID != msg.ID {
		t.Fatalf("expected stored message after releasing connection, got %+v", history)
	}

	snapshot := repo.ChatRestrictions()
	if _, ok := snapshot.Bans[channel.ID][target.ID]; !ok {
		t.Fatalf("expected ban to be visible after releasing connection")
	}

	if !repo.IsChatBanned(channel.ID, target.ID) {
		t.Fatalf("expected ban lookup to succeed after releasing connection")
	}
}

func TestPostgresChatBanTimeoutLifecycle(t *testing.T) {
	repo := openPostgresRepository(t)

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	target, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "target", Email: "target@example.com"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	expiry := time.Now().UTC().Add(5 * time.Minute)
	timeoutEvent := chat.Event{
		Type: chat.EventTypeModeration,
		Moderation: &chat.ModerationEvent{
			Action:    chat.ModerationActionTimeout,
			ChannelID: channel.ID,
			ActorID:   owner.ID,
			TargetID:  target.ID,
			ExpiresAt: &expiry,
			Reason:    "caps",
		},
		OccurredAt: time.Now().UTC(),
	}
	if err := repo.ApplyChatEvent(timeoutEvent); err != nil {
		t.Fatalf("apply timeout event: %v", err)
	}

	if _, err := repo.CreateChatMessage(channel.ID, target.ID, "should fail"); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}

	banEvent := chat.Event{
		Type: chat.EventTypeModeration,
		Moderation: &chat.ModerationEvent{
			Action:    chat.ModerationActionBan,
			ChannelID: channel.ID,
			ActorID:   owner.ID,
			TargetID:  target.ID,
			Reason:    "spam",
		},
		OccurredAt: time.Now().UTC(),
	}
	if err := repo.ApplyChatEvent(banEvent); err != nil {
		t.Fatalf("apply ban event: %v", err)
	}

	if _, err := repo.CreateChatMessage(channel.ID, target.ID, "still banned"); err == nil || !strings.Contains(err.Error(), "banned") {
		t.Fatalf("expected ban error, got %v", err)
	}

	if !repo.IsChatBanned(channel.ID, target.ID) {
		t.Fatalf("expected user to be banned")
	}
	if timeout, ok := repo.ChatTimeout(channel.ID, target.ID); !ok || timeout.Before(expiry.Add(-time.Second)) {
		t.Fatalf("expected timeout expiry to be recorded")
	}

	restrictions := repo.ListChatRestrictions(channel.ID)
	if len(restrictions) != 2 {
		t.Fatalf("expected ban and timeout restrictions, got %v", restrictions)
	}

	snapshot := repo.ChatRestrictions()
	if _, ok := snapshot.Bans[channel.ID][target.ID]; !ok {
		t.Fatalf("expected ban snapshot entry")
	}
	if actor := snapshot.BanActors[channel.ID][target.ID]; actor != owner.ID {
		t.Fatalf("expected ban actor %q, got %q", owner.ID, actor)
	}
	if reason := snapshot.BanReasons[channel.ID][target.ID]; reason != "spam" {
		t.Fatalf("expected ban reason 'spam', got %q", reason)
	}
	timeoutExpiry, ok := snapshot.Timeouts[channel.ID][target.ID]
	if !ok || timeoutExpiry.Before(expiry.Add(-time.Second)) {
		t.Fatalf("expected timeout snapshot entry")
	}
	if actor := snapshot.TimeoutActors[channel.ID][target.ID]; actor != owner.ID {
		t.Fatalf("expected timeout actor %q, got %q", owner.ID, actor)
	}
	if reason := snapshot.TimeoutReasons[channel.ID][target.ID]; reason != "caps" {
		t.Fatalf("expected timeout reason 'caps', got %q", reason)
	}
	if issued := snapshot.TimeoutIssuedAt[channel.ID][target.ID]; issued.IsZero() {
		t.Fatalf("expected timeout issued timestamp to be set")
	}

	clearTimeout := chat.Event{
		Type: chat.EventTypeModeration,
		Moderation: &chat.ModerationEvent{
			Action:    chat.ModerationActionRemoveTimeout,
			ChannelID: channel.ID,
			ActorID:   owner.ID,
			TargetID:  target.ID,
			Reason:    "resolved",
		},
		OccurredAt: time.Now().UTC(),
	}
	if err := repo.ApplyChatEvent(clearTimeout); err != nil {
		t.Fatalf("apply remove-timeout event: %v", err)
	}
	unbanEvent := chat.Event{
		Type: chat.EventTypeModeration,
		Moderation: &chat.ModerationEvent{
			Action:    chat.ModerationActionUnban,
			ChannelID: channel.ID,
			ActorID:   owner.ID,
			TargetID:  target.ID,
			Reason:    "appeal",
		},
		OccurredAt: time.Now().UTC(),
	}
	if err := repo.ApplyChatEvent(unbanEvent); err != nil {
		t.Fatalf("apply unban event: %v", err)
	}

	if repo.IsChatBanned(channel.ID, target.ID) {
		t.Fatalf("expected user to be unbanned")
	}
	if _, ok := repo.ChatTimeout(channel.ID, target.ID); ok {
		t.Fatalf("expected timeout to be cleared")
	}
	if remaining := repo.ListChatRestrictions(channel.ID); len(remaining) != 0 {
		t.Fatalf("expected no remaining restrictions, got %v", remaining)
	}
}

func TestPostgresListChatRestrictionsSkipsExpiredTimeouts(t *testing.T) {
	repo := openPostgresRepository(t)

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	active, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "active", Email: "active@example.com"})
	if err != nil {
		t.Fatalf("create active user: %v", err)
	}
	expired, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "expired", Email: "expired@example.com"})
	if err != nil {
		t.Fatalf("create expired user: %v", err)
	}

	now := time.Now().UTC()
	activeExpiry := now.Add(15 * time.Minute)
	expiredExpiry := now.Add(-2 * time.Minute)

	if err := repo.ApplyChatEvent(chat.Event{
		Type: chat.EventTypeModeration,
		Moderation: &chat.ModerationEvent{
			Action:    chat.ModerationActionTimeout,
			ChannelID: channel.ID,
			ActorID:   owner.ID,
			TargetID:  active.ID,
			Reason:    "active",
			ExpiresAt: &activeExpiry,
		},
		OccurredAt: now.Add(-time.Minute),
	}); err != nil {
		t.Fatalf("apply active timeout: %v", err)
	}

	if err := repo.ApplyChatEvent(chat.Event{
		Type: chat.EventTypeModeration,
		Moderation: &chat.ModerationEvent{
			Action:    chat.ModerationActionTimeout,
			ChannelID: channel.ID,
			ActorID:   owner.ID,
			TargetID:  expired.ID,
			Reason:    "expired",
			ExpiresAt: &expiredExpiry,
		},
		OccurredAt: now.Add(-2 * time.Minute),
	}); err != nil {
		t.Fatalf("apply expired timeout: %v", err)
	}

	restrictions := repo.ListChatRestrictions(channel.ID)
	if len(restrictions) != 1 {
		t.Fatalf("expected 1 restriction, got %v", restrictions)
	}
	if restrictions[0].TargetID != active.ID {
		t.Fatalf("expected restriction for active user, got %+v", restrictions[0])
	}
	if restrictions[0].ExpiresAt == nil || restrictions[0].ExpiresAt.Before(activeExpiry.Add(-time.Minute)) {
		t.Fatalf("expected active timeout expiry to be retained, got %+v", restrictions[0].ExpiresAt)
	}

	if _, ok := repo.ChatTimeout(channel.ID, expired.ID); ok {
		t.Fatalf("expected expired timeout to be pruned from storage")
	}
}

func TestPostgresChatReportResolution(t *testing.T) {
	repo := openPostgresRepository(t)

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	reporter, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "reporter", Email: "reporter@example.com"})
	if err != nil {
		t.Fatalf("create reporter: %v", err)
	}
	target, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "target", Email: "target@example.com"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	report, err := repo.CreateChatReport(channel.ID, reporter.ID, target.ID, "spam", "", "")
	if err != nil {
		t.Fatalf("create chat report: %v", err)
	}

	resolved, err := repo.ResolveChatReport(report.ID, owner.ID, "handled")
	if err != nil {
		t.Fatalf("resolve chat report: %v", err)
	}
	if resolved.Status != "resolved" || resolved.Resolution != "handled" {
		t.Fatalf("unexpected resolved payload: %+v", resolved)
	}
	if resolved.ResolverID != owner.ID {
		t.Fatalf("expected resolver to be %q, got %q", owner.ID, resolved.ResolverID)
	}
	if resolved.ResolvedAt == nil {
		t.Fatalf("expected resolved timestamp to be set")
	}

	pending, err := repo.ListChatReports(channel.ID, false)
	if err != nil {
		t.Fatalf("list pending chat reports: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("expected no pending reports, got %d", len(pending))
	}
	all, err := repo.ListChatReports(channel.ID, true)
	if err != nil {
		t.Fatalf("list all chat reports: %v", err)
	}
	if len(all) != 1 || all[0].ID != report.ID {
		t.Fatalf("expected resolved report to be listed, got %+v", all)
	}
}

func TestPostgresChatReportAllowsMissingMessage(t *testing.T) {
	repo := openPostgresRepository(t)

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	reporter, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "reporter", Email: "reporter@example.com"})
	if err != nil {
		t.Fatalf("create reporter: %v", err)
	}
	target, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "target", Email: "target@example.com"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}

	channel, err := repo.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	report, err := repo.CreateChatReport(channel.ID, reporter.ID, target.ID, "spam", "missing", "")
	if err != nil {
		t.Fatalf("create chat report with missing message: %v", err)
	}
	if report.MessageID != "" {
		t.Fatalf("expected report to omit missing message, got %q", report.MessageID)
	}
	listed, err := repo.ListChatReports(channel.ID, true)
	if err != nil {
		t.Fatalf("list chat reports: %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("expected single report, got %d", len(listed))
	}
	if listed[0].MessageID != "" {
		t.Fatalf("expected listed report to omit missing message, got %q", listed[0].MessageID)
	}
}

func TestPostgresTipsLifecycle(t *testing.T) {
	storage.RunRepositoryTipsLifecycle(t, postgresRepositoryFactory)
}

func TestPostgresTipReferenceUniqueness(t *testing.T) {
	repo := openPostgresRepository(t)

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	supporter, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "fan", Email: "fan@example.com"})
	if err != nil {
		t.Fatalf("create supporter: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	_, err = repo.CreateTip(storage.CreateTipParams{
		ChannelID:  channel.ID,
		FromUserID: supporter.ID,
		Amount:     domain.MustParseMoney("5"),
		Currency:   "usd",
		Provider:   "stripe",
		Reference:  "dup-ref",
	})
	if err != nil {
		t.Fatalf("create tip: %v", err)
	}

	_, err = repo.CreateTip(storage.CreateTipParams{
		ChannelID:  channel.ID,
		FromUserID: supporter.ID,
		Amount:     domain.MustParseMoney("5"),
		Currency:   "usd",
		Provider:   "stripe",
		Reference:  "dup-ref",
	})
	if err == nil {
		t.Fatal("expected duplicate tip reference to fail")
	}
}

func TestPostgresSubscriptionsLifecycle(t *testing.T) {
	storage.RunRepositorySubscriptionsLifecycle(t, postgresRepositoryFactory)
}

func TestPostgresMonetizationPrecision(t *testing.T) {
	storage.RunRepositoryMonetizationPrecision(t, postgresRepositoryFactory)
}

func TestPostgresSubscriptionReferenceUniqueness(t *testing.T) {
	repo := openPostgresRepository(t)

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	viewer, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "viewer", Email: "viewer@example.com"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	_, err = repo.CreateSubscription(storage.CreateSubscriptionParams{
		ChannelID: channel.ID,
		UserID:    viewer.ID,
		Tier:      "tier1",
		Provider:  "stripe",
		Reference: "dup-sub",
		Amount:    domain.MustParseMoney("4.99"),
		Currency:  "usd",
		Duration:  time.Hour,
	})
	if err != nil {
		t.Fatalf("create subscription: %v", err)
	}

	_, err = repo.CreateSubscription(storage.CreateSubscriptionParams{
		ChannelID: channel.ID,
		UserID:    viewer.ID,
		Tier:      "tier1",
		Provider:  "stripe",
		Reference: "dup-sub",
		Amount:    domain.MustParseMoney("4.99"),
		Currency:  "usd",
		Duration:  time.Hour,
	})
	if err == nil {
		t.Fatal("expected duplicate subscription reference to fail")
	}
}

func TestPostgresSubscriptionCancellationMetadata(t *testing.T) {
	repo := openPostgresRepository(t)

	owner, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "owner", Email: "owner@example.com", Roles: []string{"creator"}})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	viewer, err := repo.CreateUser(storage.CreateUserParams{DisplayName: "viewer", Email: "viewer@example.com"})
	if err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	channel, err := repo.CreateChannel(owner.ID, "Lobby", "gaming", nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	sub, err := repo.CreateSubscription(storage.CreateSubscriptionParams{
		ChannelID: channel.ID,
		UserID:    viewer.ID,
		Tier:      "tier1",
		Provider:  "stripe",
		Reference: "cancel-me",
		Amount:    domain.MustParseMoney("4.99"),
		Currency:  "usd",
		Duration:  time.Hour,
		AutoRenew: true,
	})
	if err != nil {
		t.Fatalf("create subscription: %v", err)
	}

	cancelled, err := repo.CancelSubscription(sub.ID, viewer.ID, "")
	if err != nil {
		t.Fatalf("cancel subscription: %v", err)
	}
	if cancelled.Status != "cancelled" {
		t.Fatalf("expected cancelled status, got %q", cancelled.Status)
	}
	if cancelled.AutoRenew {
		t.Fatalf("expected auto renew disabled after cancellation")
	}
	if cancelled.CancelledBy != viewer.ID {
		t.Fatalf("expected cancelledBy %q, got %q", viewer.ID, cancelled.CancelledBy)
	}
	if cancelled.CancelledReason != "user_cancelled" {
		t.Fatalf("expected default cancellation reason, got %q", cancelled.CancelledReason)
	}
	if cancelled.CancelledAt == nil {
		t.Fatal("expected cancellation timestamp to be set")
	}

	stored, ok := repo.GetSubscription(sub.ID)
	if !ok {
		t.Fatalf("expected to load subscription %q", sub.ID)
	}
	if stored.Status != "cancelled" || stored.CancelledBy != viewer.ID || stored.CancelledReason != "user_cancelled" {
		t.Fatalf("unexpected stored subscription after cancellation: %+v", stored)
	}
	if stored.AutoRenew {
		t.Fatalf("expected stored subscription auto renew disabled")
	}
	if stored.CancelledAt == nil {
		t.Fatal("expected stored cancellation timestamp")
	}
}

func TestPostgresStreamKeyRotation(t *testing.T) {
	storage.RunRepositoryStreamKeyRotation(t, postgresRepositoryFactory)
}

func TestPostgresChannelLookupByStreamKey(t *testing.T) {
	storage.RunRepositoryChannelLookupByStreamKey(t, postgresRepositoryFactory)
}

func TestPostgresIngestHealthSnapshots(t *testing.T) {
	storage.RunRepositoryIngestHealthSnapshots(t, postgresRepositoryFactory)
}

func TestPostgresRecordingRetention(t *testing.T) {
	storage.RunRepositoryRecordingRetention(t, postgresRepositoryFactory)
}

func TestPostgresRecordingRetentionFailures(t *testing.T) {
	storage.RunRepositoryRecordingRetentionFailures(t, postgresRepositoryFactory)
}

func TestPostgresClipExportTitleValidation(t *testing.T) {
	storage.RunRepositoryClipExportTitleValidation(t, postgresRepositoryFactory)
}

func TestPostgresStreamLifecycleWithoutIngest(t *testing.T) {
	storage.RunRepositoryStreamLifecycleWithoutIngest(t, postgresRepositoryFactory)
}

func TestPostgresStreamTimeouts(t *testing.T) {
	storage.RunRepositoryStreamTimeouts(t, postgresRepositoryFactory)
}

func applyPostgresMigrations(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("determine repository root: runtime.Caller failed")
	}

	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	migrationsDir := filepath.Join(repoRoot, "deploy", "migrations")

	entries, err := os.ReadDir(migrationsDir)
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		path := filepath.Join(migrationsDir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read migration %s: %v", entry.Name(), err)
		}
		for _, stmt := range splitSQLStatements(string(data)) {
			if stmt == "" {
				continue
			}
			if _, err := pool.Exec(ctx, stmt); err != nil {
				t.Fatalf("apply migration %s: %v", entry.Name(), err)
			}
		}
	}
}

func truncatePostgresTables(ctx context.Context, pool *pgxpool.Pool) error {
	tables, err := storage.PostgresTablesForTest(ctx, pool)
	if err != nil {
		return err
	}

	if len(tables) == 0 {
		return nil
	}
	query := fmt.Sprintf("TRUNCATE TABLE %s RESTART IDENTITY CASCADE", strings.Join(tables, ", "))
	_, err = pool.Exec(ctx, query)
	return err
}

func splitSQLStatements(script string) []string {
	parts := strings.Split(script, ";")
	statements := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		statements = append(statements, trimmed)
	}
	return statements
}
