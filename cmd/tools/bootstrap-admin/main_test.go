package main

import (
	"path/filepath"
	"testing"

	"bitriver-live/internal/storage"
)

func TestQuickstartPreservesExistingAccounts(t *testing.T) {
	repo, err := storage.NewStorage(filepath.Join(t.TempDir(), "users.json"))
	if err != nil {
		t.Fatal(err)
	}
	const email = "operator@example.org"
	user, created, err := bootstrapAdmin(repo, email, "Original", "first-password", true)
	if err != nil || !created || !user.HasRole("admin") {
		t.Fatalf("initial administrator creation failed: %v", err)
	}
	if _, err := repo.SetUserPassword(user.ID, "rotated-password"); err != nil {
		t.Fatal(err)
	}
	existing, created, err := bootstrapAdmin(repo, "OPERATOR@example.org", "New name", "first-password", true)
	if err != nil || created || existing.ID != user.ID || existing.DisplayName != "Original" {
		t.Fatalf("quickstart changed the administrator: %v", err)
	}
	if _, err := repo.AuthenticateUser(email, "rotated-password"); err != nil {
		t.Fatal("rotated password no longer works")
	}
	if _, err := repo.AuthenticateUser(email, "first-password"); err == nil {
		t.Fatal("bootstrap password was reactivated")
	}
	const viewer = "viewer@example.org"
	if _, err := repo.CreateUser(storage.CreateUserParams{Email: viewer, DisplayName: "Viewer", Password: "viewer-password", Roles: []string{"viewer"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := bootstrapAdmin(repo, viewer, "Administrator", "first-password", true); err == nil {
		t.Fatal("quickstart must report the email collision")
	}
	if account, err := repo.AuthenticateUser(viewer, "viewer-password"); err != nil || account.HasRole("admin") {
		t.Fatal("quickstart modified a viewer account")
	}
	if _, created, err := bootstrapAdmin(repo, email, "Updated", "manual-password", false); err != nil || created {
		t.Fatalf("explicit administrator maintenance failed: %v", err)
	}
	if _, err := repo.AuthenticateUser(email, "manual-password"); err != nil {
		t.Fatal("explicit password update did not take effect")
	}
}
