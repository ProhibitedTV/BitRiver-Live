package scripts_test

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// This checks documentation drift, not authenticity. Publication qualification
// must independently verify the downloaded root, signatures and public bytes.
func TestCurrentReleaseDocumentationConsistency(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	index := readRepoFile(t, repoRoot, filepath.Join("docs", "releases", "README.md"))
	tagMatch := regexp.MustCompile(`\]\((v[0-9]+\.[0-9]+\.[0-9]+-rc\.[0-9]+)\.md\)`).FindStringSubmatch(index)
	if len(tagMatch) != 2 {
		t.Fatal("release index must link a published current candidate snapshot")
	}
	tag := tagMatch[1]
	draftPath := "docs/releases/" + strings.SplitN(tag, "-", 2)[0] + "-draft.md"
	note := readRepoFile(t, repoRoot, filepath.Join("docs", "releases", tag+".md"))
	metadata := func(pattern string) string {
		t.Helper()
		matches := regexp.MustCompile(pattern).FindAllStringSubmatch(note, -1)
		if len(matches) != 1 {
			t.Fatalf("%s must have exactly one match for %q", tag, pattern)
		}
		return matches[0][1]
	}
	root := metadata("Signed release-set SHA-256: `([a-f0-9]{64})`")
	source := metadata("Source commit: `([a-f0-9]{40})`")
	run := metadata(`Release workflow: \[([0-9]+)\]`)
	if !strings.Contains(note, "/actions/runs/"+run+")") {
		t.Error("workflow link does not match the snapshot run number")
	}
	digestPattern := regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	digests := map[string]string{}
	for _, name := range []string{"bitriver-live", "bitriver-viewer", "bitriver-srs-controller", "bitriver-transcoder", "bitriver-ome-config"} {
		for _, line := range strings.Split(note, "\n") {
			fields := strings.Split(line, "|")
			if len(fields) != 4 || strings.TrimSpace(fields[1]) != "`"+name+"`" {
				continue
			}
			if _, exists := digests[name]; exists {
				t.Fatalf("current snapshot repeats image %s", name)
			}
			digest := strings.Trim(strings.TrimSpace(fields[2]), "`")
			if !digestPattern.MatchString(digest) {
				t.Fatalf("current snapshot has malformed digest for %s", name)
			}
			digests[name] = digest
		}
		if _, exists := digests[name]; !exists {
			t.Fatalf("current snapshot must name exact digest for %s", name)
		}
	}
	for _, path := range []string{
		"README.md", "SUPPORT.md", "docs/quickstart.md",
		"docs/installing-on-ubuntu.md", "docs/viewer-deployment.md",
		"docs/production-status.md", "docs/production-release.md",
		draftPath,
	} {
		content := readRepoFile(t, repoRoot, filepath.FromSlash(path))
		if !strings.Contains(content, tag) {
			t.Errorf("%s must reference current published candidate %s", path, tag)
		}
		if path == "docs/installing-on-ubuntu.md" {
			if !strings.Contains(content, source) || !strings.Contains(content, run) {
				t.Errorf("%s must match the %s source commit and workflow run", path, tag)
			}
		}
		if path == "docs/installing-on-ubuntu.md" || path == "docs/production-status.md" || path == "docs/production-release.md" || path == draftPath {
			if !strings.Contains(content, root) {
				t.Errorf("%s must agree with current candidate signed-root hash", path)
			}
		}
		if path == "docs/viewer-deployment.md" {
			reference := "ghcr.io/prohibitedtv/bitriver-viewer:" + tag + "@" + digests["bitriver-viewer"]
			if !strings.Contains(content, reference) {
				t.Error("viewer deployment example must pair current candidate with its exact signed digest")
			}
		}
	}
}
