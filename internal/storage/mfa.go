package storage

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bitriver-live/internal/domain"
)

// GetMFASettings returns stored MFA settings for the provided user.
func (s *Storage) GetMFASettings(userID string) (domain.MFASettings, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	settings, ok := s.data.MFASettings[userID]
	if !ok {
		return domain.MFASettings{}, false, nil
	}
	settings.RecoveryCodes = slices.Clone(settings.RecoveryCodes)
	return settings, true, nil
}

// UpsertMFASettings creates or updates MFA settings for the provided user.
func (s *Storage) UpsertMFASettings(settings domain.MFASettings) (domain.MFASettings, error) {
	userID := strings.TrimSpace(settings.UserID)
	if userID == "" {
		return domain.MFASettings{}, fmt.Errorf("userID is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.data.Users[userID]; !ok {
		return domain.MFASettings{}, fmt.Errorf("user %s not found", userID)
	}

	updatedData := cloneDataset(s.data)
	now := time.Now().UTC()
	existing, ok := updatedData.MFASettings[userID]
	if ok && settings.CreatedAt.IsZero() {
		settings.CreatedAt = existing.CreatedAt
	}
	if settings.CreatedAt.IsZero() {
		settings.CreatedAt = now
	}
	settings.UpdatedAt = now
	settings.UserID = userID
	settings.RecoveryCodes = slices.Clone(settings.RecoveryCodes)
	updatedData.MFASettings[userID] = settings

	if err := s.persistDataset(updatedData); err != nil {
		return domain.MFASettings{}, err
	}

	s.data = updatedData
	settings.RecoveryCodes = slices.Clone(settings.RecoveryCodes)
	return settings, nil
}

// DeleteMFASettings removes MFA settings for the provided user.
func (s *Storage) DeleteMFASettings(userID string) error {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return fmt.Errorf("userID is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.data.MFASettings[userID]; !ok {
		return nil
	}

	updatedData := cloneDataset(s.data)
	delete(updatedData.MFASettings, userID)

	if err := s.persistDataset(updatedData); err != nil {
		return err
	}

	s.data = updatedData
	return nil
}

// CommitMFA applies verification or disable only to the snapshot that was checked.
// A stale verification must never restore a spent recovery code.
func (s *Storage) CommitMFA(previous domain.MFASettings, next *domain.MFASettings) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.data.MFASettings[previous.UserID]
	if !ok || current.Secret != previous.Secret || !current.UpdatedAt.Equal(previous.UpdatedAt) || !slices.Equal(current.RecoveryCodes, previous.RecoveryCodes) {
		return false, nil
	}
	data := cloneDataset(s.data)
	if next == nil {
		delete(data.MFASettings, previous.UserID)
	} else {
		current.Enabled = next.Enabled
		current.EnabledAt = next.EnabledAt
		current.LastUsedAt = next.LastUsedAt
		current.RecoveryCodes = slices.Clone(next.RecoveryCodes)
		current.UpdatedAt = time.Now().UTC()
		data.MFASettings[previous.UserID] = current
	}
	if err := s.persistDataset(data); err != nil {
		return false, fmt.Errorf("commit MFA: %w", err)
	}
	s.data = data
	return true, nil
}
