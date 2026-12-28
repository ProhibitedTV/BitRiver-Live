package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHardwareProfile(t *testing.T) {
	for _, tc := range []struct {
		cpu          int
		memory       uint64
		name, ladder string
		min, max     int
	}{
		{16, 0, "light", "720p:2800", 2, 8},
		{5, 32 * gib, "light", "720p:2800", 2, 8},
		{16, 12*gib - 1, "light", "720p:2800", 2, 8},
		{6, 12 * gib, "balanced", "720p:3200,480p:1500", 3, 12},
		{7, 64 * gib, "balanced", "720p:3200,480p:1500", 3, 12},
		{8, 16*gib - 1, "balanced", "720p:3200,480p:1500", 3, 12},
		{8, 16 * gib, "full", "1080p:6000,720p:4000,480p:2500", 5, 15},
	} {
		p := sizeHardware("docker", tc.cpu, tc.memory)
		if p.Name != tc.name || p.Ladder != tc.ladder || p.DBMin != tc.min || p.DBMax != tc.max {
			t.Errorf("%d CPUs, %d bytes: got %+v", tc.cpu, tc.memory, p)
		}
		if !strings.Contains(p.summary(), tc.name) || !strings.Contains(p.summary(), tc.ladder) {
			t.Errorf("incomplete preview: %s", p.summary())
		}
	}
}

func stubDockerHardware(t *testing.T, report string, err error) {
	t.Helper()
	saved := doctorCommandOutput
	t.Cleanup(func() { doctorCommandOutput = saved })
	doctorCommandOutput = func(name string, args ...string) (string, error) {
		if name != "docker" || strings.Join(args, " ") != "info --format {{.NCPU}} {{.MemTotal}}" {
			t.Fatalf("unexpected hardware query %s %v", name, args)
		}
		return report, err
	}
}

func TestHardwareFallback(t *testing.T) {
	for _, tc := range []struct {
		report string
		err    error
	}{
		{"", nil}, {"0 123", nil}, {"-1 123", nil}, {"4 -1", nil}, {"8 0", nil},
		{"6 none", nil}, {"x 123", nil}, {"6 123 456", nil}, {"8 17179869184", errors.New("timeout")},
	} {
		t.Run(tc.report, func(t *testing.T) {
			stubDockerHardware(t, tc.report, tc.err)
			p := recommendHardware()
			if p.Source != "host" || p.CPUs != runtime.NumCPU() || !strings.Contains(p.summary(), "host estimate") {
				t.Fatalf("expected host fallback, got %+v", p)
			}
		})
	}
}

func TestHardwareEnvInit(t *testing.T) {
	sample, err := os.ReadFile(defaultExampleEnv())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		seed []byte
	}{
		{"missing", nil}, {"empty", []byte("# setup\n")}, {"sample", sample},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".env")
			if tc.seed != nil {
				if err := os.WriteFile(path, tc.seed, 0600); err != nil {
					t.Fatal(err)
				}
			}
			initialize := func() (map[string]string, string) {
				t.Helper()
				output := captureStdout(t, func() {
					if err := runEnvInit([]string{"--env-file", path}); err != nil {
						t.Fatal(err)
					}
				})
				values, err := loadEnvValues(path, false)
				if err != nil {
					t.Fatal(err)
				}
				return values, output
			}
			stubDockerHardware(t, "6 12884901888", nil)
			values, output := initialize()
			if values[videoLadderKey] != "720p:3200,480p:1500" || values[poolMinKey] != "3" || values[poolMaxKey] != "12" || !strings.Contains(output, "Applied first-run settings: balanced") {
				t.Fatalf("expected balanced profile, got %s", output)
			}
			stubDockerHardware(t, "16 34359738368", nil)
			next, rerun := initialize()
			for _, key := range []string{videoLadderKey, poolMinKey, poolMaxKey, "BITRIVER_LIVE_ADMIN_PASSWORD", "BITRIVER_POSTGRES_PASSWORD", "BITRIVER_OME_API_TOKEN"} {
				if values[key] == "" || next[key] != values[key] {
					t.Errorf("changed or missing %s", key)
				}
				if strings.Contains(key, "PASSWORD") && strings.Contains(output+rerun, values[key]) {
					t.Error("secret in setup output")
				}
			}
			if strings.Contains(rerun, "Applied first-run") || next["BITRIVER_LIVE_MODE"] != "production" {
				t.Error("unexpected reconfiguration")
			}
		})
	}
}

func TestHardwarePreservesExistingAndCustomValues(t *testing.T) {
	saved := doctorCommandOutput
	t.Cleanup(func() { doctorCommandOutput = saved })
	doctorCommandOutput = func(string, ...string) (string, error) {
		t.Fatal("should not probe for existing settings")
		return "", nil
	}
	for _, tc := range []struct {
		name, seed, ladder, min, max string
		custom                       bool
	}{
		{"manual", "BITRIVER_TRANSCODE_LADDER=480p:900\nBITRIVER_LIVE_POSTGRES_MIN_CONNS=1\nBITRIVER_LIVE_POSTGRES_MAX_CONNS=9\n", "480p:900", "1", "9", false},
		{"partial", "BITRIVER_LIVE_POSTGRES_MAX_CONNS=20\n", "", "5", "20", false},
		{"existing default", "BITRIVER_TRANSCODE_LADDER=\nBITRIVER_LIVE_POSTGRES_MIN_CONNS=5\nBITRIVER_LIVE_POSTGRES_MAX_CONNS=15\n", "", "5", "15", false},
		{"custom template", "BITRIVER_TRANSCODE_LADDER=\nBITRIVER_LIVE_POSTGRES_MIN_CONNS=1\nBITRIVER_LIVE_POSTGRES_MAX_CONNS=15\n", "", "1", "15", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".env")
			seedPath := path
			args := []string{"--env-file", path}
			if tc.custom {
				seedPath += ".example"
				args = append(args, "--example", seedPath)
			}
			if err := os.WriteFile(seedPath, []byte(tc.seed), 0600); err != nil {
				t.Fatal(err)
			}
			if err := runEnvInit(args); err != nil {
				t.Fatal(err)
			}
			values, err := loadEnvValues(path, false)
			if err != nil {
				t.Fatal(err)
			}
			if values[videoLadderKey] != tc.ladder || values[poolMinKey] != tc.min || values[poolMaxKey] != tc.max {
				t.Error("operator settings changed")
			}
		})
	}
}

func TestHardwareWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows resource probes")
	}
	if memory, err := detectTotalMemoryBytes(); err != nil || memory == 0 {
		t.Fatalf("memory=%d, err=%v", memory, err)
	}
	dir := t.TempDir()
	if available, err := detectFreeDiskBytes(detectDiskPath(dir)); err != nil || available == 0 {
		t.Fatalf("disk=%d, err=%v", available, err)
	}
}
