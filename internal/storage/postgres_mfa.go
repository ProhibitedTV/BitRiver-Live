package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"bitriver-live/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// GetMFASettings returns mfasettings from the configured backing services.
func (r *postgresRepository) GetMFASettings(userID string) (domain.MFASettings, bool, error) {
	if r == nil || r.pool == nil {
		return domain.MFASettings{}, false, ErrPostgresUnavailable
	}

	userID = strings.TrimSpace(userID)
	if userID == "" {
		return domain.MFASettings{}, false, fmt.Errorf("userID is required")
	}

	var settings domain.MFASettings
	err := r.withConn(func(ctx context.Context, conn *pgxpool.Conn) error {
		row := conn.QueryRow(ctx, `
SELECT user_id, secret, recovery_codes, enabled, created_at, updated_at, enabled_at, last_used_at
FROM auth_mfa
WHERE user_id = $1
`, userID)
		return row.Scan(
			&settings.UserID,
			&settings.Secret,
			&settings.RecoveryCodes,
			&settings.Enabled,
			&settings.CreatedAt,
			&settings.UpdatedAt,
			&settings.EnabledAt,
			&settings.LastUsedAt,
		)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.MFASettings{}, false, nil
	}
	if err != nil {
		return domain.MFASettings{}, false, fmt.Errorf("get mfa settings: %w", err)
	}
	settings.CreatedAt = settings.CreatedAt.UTC()
	settings.UpdatedAt = settings.UpdatedAt.UTC()
	if settings.EnabledAt != nil {
		enabledAt := settings.EnabledAt.UTC()
		settings.EnabledAt = &enabledAt
	}
	if settings.LastUsedAt != nil {
		lastUsed := settings.LastUsedAt.UTC()
		settings.LastUsedAt = &lastUsed
	}
	return settings, true, nil
}

// UpsertMFASettings performs upsert mfasettings and returns an error when dependent systems reject the operation.
func (r *postgresRepository) UpsertMFASettings(settings domain.MFASettings) (domain.MFASettings, error) {
	if r == nil || r.pool == nil {
		return domain.MFASettings{}, ErrPostgresUnavailable
	}

	userID := strings.TrimSpace(settings.UserID)
	if userID == "" {
		return domain.MFASettings{}, fmt.Errorf("userID is required")
	}
	if settings.RecoveryCodes == nil {
		settings.RecoveryCodes = []string{}
	}

	now := time.Now().UTC()
	if settings.CreatedAt.IsZero() {
		settings.CreatedAt = now
	}
	settings.UpdatedAt = now
	settings.UserID = userID

	upsertErr := r.withConn(func(ctx context.Context, conn *pgxpool.Conn) error {
		_, err := conn.Exec(ctx, `
INSERT INTO auth_mfa (user_id, secret, recovery_codes, enabled, created_at, updated_at, enabled_at, last_used_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (user_id) DO UPDATE
SET secret = EXCLUDED.secret,
    recovery_codes = EXCLUDED.recovery_codes,
    enabled = EXCLUDED.enabled,
    updated_at = EXCLUDED.updated_at,
    enabled_at = EXCLUDED.enabled_at,
    last_used_at = EXCLUDED.last_used_at
`, settings.UserID, settings.Secret, settings.RecoveryCodes, settings.Enabled, settings.CreatedAt, settings.UpdatedAt, settings.EnabledAt, settings.LastUsedAt)
		return err
	})
	if upsertErr != nil {
		return domain.MFASettings{}, fmt.Errorf("upsert mfa settings: %w", upsertErr)
	}
	return settings, nil
}

// DeleteMFASettings deletes mfasettings and returns an error when persistence or validation fails.
func (r *postgresRepository) DeleteMFASettings(userID string) error {
	if r == nil || r.pool == nil {
		return ErrPostgresUnavailable
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return fmt.Errorf("userID is required")
	}
	return r.withConn(func(ctx context.Context, conn *pgxpool.Conn) error {
		_, err := conn.Exec(ctx, `DELETE FROM auth_mfa WHERE user_id = $1`, userID)
		return err
	})
}

// CommitMFA conditionally updates or deletes the checked row in one statement.
func (r *postgresRepository) CommitMFA(previous domain.MFASettings, next *domain.MFASettings) (bool, error) {
	if r == nil || r.pool == nil {
		return false, ErrPostgresUnavailable
	}
	const match = " WHERE user_id = $1 AND secret = $2 AND updated_at = $3 AND recovery_codes = $4"
	query := "DELETE FROM auth_mfa" + match
	args := []any{previous.UserID, previous.Secret, previous.UpdatedAt, previous.RecoveryCodes}
	if next != nil {
		query = "UPDATE auth_mfa SET enabled = $5, enabled_at = $6, last_used_at = $7, recovery_codes = $8, updated_at = clock_timestamp()" + match
		args = append(args, next.Enabled, next.EnabledAt, next.LastUsedAt, next.RecoveryCodes)
	}
	var changed bool
	err := r.withConn(func(ctx context.Context, conn *pgxpool.Conn) error {
		tag, err := conn.Exec(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("commit MFA: %w", err)
		}
		changed = tag.RowsAffected() == 1
		return nil
	})
	return changed, err
}
