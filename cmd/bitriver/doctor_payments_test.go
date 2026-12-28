package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPaymentDoctorFirstRun(t *testing.T) {
	// Use the tracked Compose file as a fixture. Never examine a developer's
	// own settings or initialize a key to check the default.
	data, err := os.ReadFile(defaultComposeFile())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	oldRoot := cachedRepoRoot
	oldCommand := doctorCommandOutput
	cachedRepoRoot = root
	doctorCommandOutput = func(string, ...string) (string, error) {
		t.Fatal("payment check invoked a host command")
		return "", nil
	}
	t.Cleanup(func() { cachedRepoRoot = oldRoot; doctorCommandOutput = oldCommand })
	if err := os.Mkdir(filepath.Join(root, "deploy"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(defaultComposeFile(), data, 0600); err != nil {
		t.Fatal(err)
	}
	if !runDoctor([]string{"--payments"}) {
		t.Fatal("fresh install blocked")
	}
	if got := checkPaymentFiles(""); got.State != "off" || got.CreatorSetup {
		t.Fatalf("unexpected fresh state: %+v", got)
	}
	for _, path := range []string{filepath.Join(root, "deploy", "data"), defaultEnvFile()} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("unexpected file created")
		}
	}
	if err := os.WriteFile(defaultComposeFile(), []byte("services:\n  other:\n    volumes:\n      - ./data:/var/lib/bitriver-live\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := checkPaymentFiles(""); got.State != "invalid" {
		t.Fatal("custom layout reported as off")
	}
}

func TestPaymentDoctorOutput(t *testing.T) {
	const settings = `{"apiOrigin":"https://stream.example.org","servers":["https://secret.example.org"]}`
	const stores = `[{"channelId":"privateChannel","ownerId":"privateOwner","storeId":"privateStore","serverUrl":"https://secret.example.org","apiKey":"privateFixtureOnly"}]`
	for _, tt := range []struct {
		state, creator, operators string
		count                     int
	}{
		{"off", "", "", 0},
		{"setup", settings, "", 0},
		{"configured", "", stores, 1},
		{"configured", settings, stores, 1},
		{"invalid", settings, stores + "trailing", 0},
		{"invalid", settings + "trailing", stores, 0},
	} {
		t.Run(tt.state, func(t *testing.T) {
			root := t.TempDir()
			for name, contents := range map[string]string{"btcpay-connect.json": tt.creator, "btcpay-stores.json": tt.operators} {
				if contents != "" {
					if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, machine := range []bool{false, true} {
				var out bytes.Buffer
				ok := runPaymentDoctor(doctorOptions{Payments: true, DataDir: root, JSON: machine}, &out)
				if ok != (tt.state != "invalid") {
					t.Fatal("wrong exit status")
				}
				for _, private := range []string{root, "privateFixtureOnly", "privateStore", "privateChannel", "privateOwner", "example.org", "trailing"} {
					if strings.Contains(out.String(), private) {
						t.Fatal("output included private data")
					}
				}
				if machine {
					var r paymentReport
					if err := json.Unmarshal(out.Bytes(), &r); err != nil {
						t.Fatal(err)
					}
					if r.State != tt.state || r.Scope != "local_files_only" || r.OperatorBindings != tt.count || len(r.Guidance) == 0 {
						t.Fatal("missing or inaccurate local report")
					}
				} else if !strings.Contains(out.String(), strings.ToUpper(tt.state)) || !strings.Contains(out.String(), "local files only") {
					t.Fatal("missing status or scope")
				}
			}
		})
	}
}

func TestPaymentDoctorFlags(t *testing.T) {
	opts, err := parseDoctorArgs([]string{"--payments", "--json", "--data-dir", "folder with spaces"})
	if err != nil || !opts.JSON || !opts.Payments || opts.DataDir != "folder with spaces" {
		t.Fatalf("unexpected options: %+v %v", opts, err)
	}
	if got := checkPaymentFiles(filepath.Join(t.TempDir(), "missing")); got.State != "invalid" {
		t.Fatal("a missing explicit directory must never look disabled")
	}
	for _, args := range [][]string{{"--payments", "--data-dir", " "}, {"--payments", "--env-file", "custom"}, {"--payments", "--compose-file", "custom"}, {"--payments", "ambiguous"}, {"--data-dir", "unselected"}} {
		if _, err := parseDoctorArgs(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if opts, err := parseDoctorArgs([]string{"--json", "--min-cpu", "2"}); err != nil || opts.Payments || opts.MinCPU != 2 {
		t.Fatal("normal doctor changed")
	}
}
