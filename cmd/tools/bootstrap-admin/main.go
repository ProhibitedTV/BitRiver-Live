// Command bootstrap-admin seeds or updates an administrator account in the datastore.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"bitriver-live/internal/domain"
	"bitriver-live/internal/storage"
)

func main() {
	var (
		postgresDSN string
		email       string
		displayName string
		password    string
	)

	flag.StringVar(&postgresDSN, "postgres-dsn", "", "Postgres connection string")
	flag.StringVar(&email, "email", "", "Email address for the admin account")
	flag.StringVar(&displayName, "name", "Administrator", "Display name for the admin account")
	flag.StringVar(&password, "password", "", "Password for the admin account")
	quickstart := flag.Bool("quickstart", false, "seed a missing administrator from the running Compose service environment without updating existing accounts")
	flag.Parse()

	if *quickstart {
		postgresDSN = os.Getenv("BITRIVER_LIVE_POSTGRES_DSN")
		email = os.Getenv("BITRIVER_LIVE_ADMIN_EMAIL")
		password = os.Getenv("BITRIVER_LIVE_ADMIN_PASSWORD")
	}

	if postgresDSN == "" {
		fatalf("--postgres-dsn is required")
	}
	if strings.TrimSpace(email) == "" {
		fatalf("--email is required")
	}
	if len(password) < 8 {
		fatalf("--password must be at least 8 characters")
	}
	if strings.TrimSpace(displayName) == "" {
		fatalf("--name cannot be empty")
	}

	repo, err := openRepository(postgresDSN)
	if err != nil {
		fatalf("open datastore: %v", err)
	}
	defer closeRepository(repo)

	email = strings.TrimSpace(email)
	displayName = strings.TrimSpace(displayName)

	user, created, err := bootstrapAdmin(repo, email, displayName, password, *quickstart)
	if err != nil {
		fatalf("bootstrap admin: %v", err)
	}

	if *quickstart && !created {
		fmt.Println("Administrator already exists. Sign in with your current password. No account details were changed.")
		return
	}
	state := "updated"
	if created {
		state = "created"
	}
	fmt.Printf("Admin user %s (%s) %s successfully.\n", user.Email, user.DisplayName, state)
	fmt.Println("Remember to rotate this password after the first login.")
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func openRepository(postgresDSN string) (storage.Repository, error) {
	return storage.NewPostgresRepository(postgresDSN)
}

func closeRepository(repo storage.Repository) {
	type closer interface {
		Close(context.Context) error
	}
	if c, ok := repo.(closer); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.Close(ctx)
	}
}

func bootstrapAdmin(repo storage.Repository, email, displayName, password string, createOnly bool) (domain.User, bool, error) {
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))
	users := repo.ListUsers()
	for _, existing := range users {
		if strings.EqualFold(existing.Email, normalizedEmail) {
			if createOnly {
				if !existing.HasRole("admin") {
					return domain.User{}, false, fmt.Errorf("the configured email already belongs to a non-admin account. Set BITRIVER_LIVE_ADMIN_EMAIL to your administrator's email before retrying")
				}
				return existing, false, nil
			}
			return updateAdmin(repo, existing, displayName, password)
		}
	}

	user, err := repo.CreateUser(storage.CreateUserParams{
		DisplayName: displayName,
		Email:       normalizedEmail,
		Roles:       []string{"admin"},
		Password:    password,
	})
	if err != nil {
		return domain.User{}, false, err
	}
	return user, true, nil
}

func updateAdmin(repo storage.Repository, existing domain.User, displayName, password string) (domain.User, bool, error) {
	roles := ensureAdminRole(existing.Roles)

	var update storage.UserUpdate
	if existing.DisplayName != displayName {
		update.DisplayName = &displayName
	}
	if !equalStringSlices(existing.Roles, roles) {
		update.Roles = &roles
	}

	updated := existing
	var err error
	if update.DisplayName != nil || update.Roles != nil {
		updated, err = repo.UpdateUser(existing.ID, update)
		if err != nil {
			return domain.User{}, false, err
		}
	}

	updated, err = repo.SetUserPassword(updated.ID, password)
	if err != nil {
		return domain.User{}, false, err
	}
	return updated, false, nil
}

func ensureAdminRole(existing []string) []string {
	seen := make(map[string]struct{})
	for _, role := range existing {
		trimmed := strings.TrimSpace(role)
		if trimmed == "" {
			continue
		}
		normalized := strings.ToLower(trimmed)
		seen[normalized] = struct{}{}
	}
	seen["admin"] = struct{}{}
	roles := make([]string, 0, len(seen))
	for role := range seen {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	return roles
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
