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
		// The draft also records earlier candidates and recovery hashes.
		// Check the published paragraph separately from that history.
		if path == draftPath {
			_, paragraph, found := strings.Cut(content, "]("+tag+".md) was published")
			if !found {
				t.Fatalf("%s lacks a publication paragraph for %s", path, tag)
			}
			paragraph, _, _ = strings.Cut(strings.ReplaceAll(paragraph, "\r\n", "\n"), "\n\n")
			content = tag + paragraph
		}
		check := func(pattern, want string) {
			t.Helper()
			if !allReleaseValuesMatch(content, pattern, want) {
				t.Errorf("%s must consistently identify %s (%s)", path, want, pattern)
			}
		}
		check(`\bv\d+\.\d+\.\d+-rc\.\d+\b`, tag)
		switch path {
		case "docs/installing-on-ubuntu.md", "docs/production-status.md", "docs/production-release.md", draftPath:
			check(`\b[a-f0-9]{64}\b`, root)
		}
		switch path {
		case "docs/installing-on-ubuntu.md":
			check(`\b[a-f0-9]{40}\b`, source)
			check(`\b[0-9]{10,}\b`, run)
		case "docs/production-status.md", draftPath:
			check("`([a-f0-9]{8})`", source[:8])
			check(`\b[0-9]{10,}\b`, run)
		}
		if path == "docs/viewer-deployment.md" {
			reference := "ghcr.io/prohibitedtv/bitriver-viewer:" + tag + "@" + digests["bitriver-viewer"]
			if !strings.Contains(content, reference) {
				t.Error("viewer deployment example must pair current candidate with its exact signed digest")
			}
		}
	}
}

func allReleaseValuesMatch(content, pattern, want string) bool {
	values := regexp.MustCompile(pattern).FindAllStringSubmatch(content, -1)
	for _, match := range values {
		if match[len(match)-1] != want {
			return false
		}
	}
	return len(values) > 0
}

func TestReleaseValuesRejectMixedCandidates(t *testing.T) {
	const tag = "v1.2.3-rc.23"
	const pattern = `\bv\d+\.\d+\.\d+-rc\.\d+\b`
	for _, doc := range []string{"", tag + " and v1.2.3-rc.13", tag + " and v1.2.3-rc.230"} {
		if allReleaseValuesMatch(doc, pattern, tag) {
			t.Errorf("accepted missing or contradictory candidate in %q", doc)
		}
	}
}
