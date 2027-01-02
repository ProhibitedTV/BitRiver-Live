package scripts_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestViewerSecurityPatchesAreLocked(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, repoRoot, filepath.Join("web", "viewer", "package-lock.json"))), &lock); err != nil {
		t.Fatalf("decode viewer security lock: %v", err)
	}
	// Check nested copies too: an override string alone cannot prove that every
	// consumer resolves the reviewed patch. npm ci/audit remain separate gates.
	for name, want := range map[string]string{
		"cross-spawn":                     "7.1.2",
		"glob":                            "15.0.21",
		"@isaacs/nonrecursive-glob-match": "1.1.15",
		"js-yaml":                         "4.4.1",
		"handlebars":                      "4.7.10",
		"minimatch":                       "11.0.33",
		"next":                            "16.5.3",
		"parse5":                          "8.1.1",
		"semver":                          "7.8.6",
		"sharp":                           "0.35.6",
		"source-map-js":                   "1.2.2",
		"ws":                              "8.23.4",
		"zod":                             "4.6.7",
	} {
		found := false
		for path, pkg := range lock.Packages {
			if path != "node_modules/"+name && !strings.HasSuffix(path, "/node_modules/"+name) {
				continue
			}
			// Legacy consumers use separate majors. Still require the modern copy.
			if (name == "js-yaml" && pkg.Version == "3.16.1") ||
				(name == "minimatch" && pkg.Version == "3.1.5") ||
				(name == "semver" && pkg.Version == "6.3.2") {
				continue
			}
			found = true
			if pkg.Version != want {
				t.Errorf("%s version=%q, want reviewed security patch %q", path, pkg.Version, want)
			}
		}
		if !found {
			t.Errorf("viewer lock missing security dependency %s", name)
		}
	}
}
