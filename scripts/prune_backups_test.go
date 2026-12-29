package scripts_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestPruneBackupsProtectsVerifiedSets(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("packaged Linux retention job")
	}
	dir := filepath.Join(t.TempDir(), "local backups")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	set := func(day int, expired bool) string {
		t.Helper()
		name := fmt.Sprintf("bitriver-postgres-202609%02dT020000Z.sql.gz", day)
		path := filepath.Join(dir, name)
		write(path, "archive")
		write(path+".manifest.json", "{}")
		write(path+".sha256", fmt.Sprintf("%x  %s\n%x  %s.manifest.json\n",
			sha256.Sum256([]byte("archive")), name, sha256.Sum256([]byte("{}")), name))
		if expired {
			old := time.Now().Add(-30 * 24 * time.Hour)
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
		return path
	}
	recent := set(1, false)
	expired := set(2, true)
	protected := []string{set(3, true), set(4, true), set(5, true)}
	missing, empty, corrupt, linked := set(6, true), set(7, true), set(8, true), set(9, true)
	if err := os.Remove(missing + ".sha256"); err != nil {
		t.Fatal(err)
	}
	write(empty+".manifest.json", "")
	write(corrupt+".manifest.json", "changed")
	if err := os.Remove(linked); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(protected[0], linked); err != nil {
		t.Fatal(err)
	}
	run := func(keep, days string, wantSuccess bool) {
		t.Helper()
		cmd := exec.Command("bash", "prune-backups.sh")
		cmd.Env = append(os.Environ(), "BITRIVER_BACKUP_DIR="+dir,
			"BITRIVER_BACKUP_KEEP_MIN="+keep, "BITRIVER_BACKUP_RETENTION_DAYS="+days)
		if out, err := cmd.CombinedOutput(); (err == nil) != wantSuccess {
			t.Fatalf("keep=%s days=%s: %v\n%s", keep, days, err, out)
		}
	}
	for _, policy := range [][2]string{{"0", "14"}, {"-1", "14"}, {"3", "-1"}, {"3", "two"}} {
		run(policy[0], policy[1], false)
		if _, err := os.Stat(expired); err != nil {
			t.Fatalf("invalid policy modified backups: %v", err)
		}
	}
	run("3", "14", true)
	run("3", "14", true)
	for _, suffix := range []string{"", ".manifest.json", ".sha256"} {
		if _, err := os.Lstat(expired + suffix); !os.IsNotExist(err) {
			t.Errorf("expected removal of expired file %s: %v", expired+suffix, err)
		}
		for _, path := range []string{recent, protected[0], protected[1], protected[2], missing, empty, corrupt, linked} {
			if path == missing && suffix == ".sha256" {
				continue
			}
			if _, err := os.Lstat(path + suffix); err != nil {
				t.Errorf("expected retention: %v", err)
			}
		}
	}
}
