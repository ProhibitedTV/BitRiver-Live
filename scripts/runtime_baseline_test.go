package scripts_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestViewerLockRetainsOptionalWASMDependencies(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	var lock struct {
		Packages map[string]struct {
			Dependencies     map[string]string `json:"dependencies"`
			PeerDependencies map[string]string `json:"peerDependencies"`
		} `json:"packages"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, repoRoot, filepath.Join("web", "viewer", "package-lock.json"))), &lock); err != nil {
		t.Fatalf("decode viewer lock: %v", err)
	}
	// Windows lock updates can prune these transitive entries even though Alpine
	// npm ci needs them. This is a structural guard, not a semver/install oracle.
	for _, source := range []string{
		"node_modules/@img/sharp-wasm32",
		"node_modules/@napi-rs/wasm-runtime",
	} {
		pkg, exists := lock.Packages[source]
		if !exists {
			t.Errorf("viewer lock missing optional WASM consumer %s", source)
			continue
		}
		for _, dependencies := range []map[string]string{pkg.Dependencies, pkg.PeerDependencies} {
			for name, version := range dependencies {
				_, nested := lock.Packages[source+"/node_modules/"+name]
				_, hoisted := lock.Packages["node_modules/"+name]
				if !nested && !hoisted {
					t.Errorf("viewer lock missing %s (%s), required by %s; regenerate with a clean Alpine dependency directory and verify npm ci on both platforms", name, version, source)
				}
			}
		}
	}
}

const (
	goToolchainVersion = "1.26.12"
	goMinimumVersion   = "1.26.0"
	nodeMajorVersion   = "24"
)

func TestGoRuntimeBaselineIsAligned(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	if got := strings.TrimSpace(readRepoFile(t, repoRoot, ".go-version")); got != goToolchainVersion {
		t.Fatalf(".go-version=%q, want %q", got, goToolchainVersion)
	}

	goMod := readRepoFile(t, repoRoot, "go.mod")
	if !hasGoDirective(goMod, goMinimumVersion) {
		t.Fatalf("go.mod must declare go %s", goMinimumVersion)
	}

	dockerfiles := map[string]string{
		"Dockerfile":                    "",
		"cmd/transcoder/Dockerfile":     "-alpine",
		"cmd/srs-controller/Dockerfile": "-alpine",
		"deploy/ome-config/Dockerfile":  "",
	}
	for path, variant := range dockerfiles {
		contents := readRepoFile(t, repoRoot, path)
		want := "golang:" + goToolchainVersion + variant
		if got := firstStageImage(contents); got != want {
			t.Errorf("%s builder image = %q, want %q", path, got, want)
		}
		for _, required := range []string{"GOTOOLCHAIN=local", "cmd/tools/production-module", "go.production.mod", "cmd/tools/verify-production-binary"} {
			if !strings.Contains(contents, required) {
				t.Errorf("%s missing production dependency invariant %q", path, required)
			}
		}
	}

	setupAction := readRepoFile(t, repoRoot, filepath.Join(".github", "actions", "setup-go", "action.yml"))
	if !strings.Contains(setupAction, "default: .go-version") {
		t.Fatal("setup-go action must default to the exact .go-version toolchain")
	}
	releaseWorkflow := readRepoFile(t, repoRoot, filepath.Join(".github", "workflows", "release.yml"))
	if strings.Contains(releaseWorkflow, "go-version-file: 'go.mod'") {
		t.Fatal("release workflow must not infer an unpatched Go toolchain from go.mod")
	}
	if strings.Contains(releaseWorkflow, "actions/setup-go@") {
		t.Fatal("release workflow must use the shared pinned setup-go action")
	}
	if count := strings.Count(releaseWorkflow, "uses: ./.github/actions/setup-go"); count != 6 {
		t.Fatalf("release workflow shared Go setup count=%d, want 6", count)
	}
}

// These Dockerfiles compile in the first stage. A comment, a later stage or
// a tag with the expected prefix is not evidence of the compiler in use.
func firstStageImage(contents string) string {
	for line := range strings.SplitSeq(contents, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "FROM") {
			continue
		}
		if strings.HasPrefix(fields[1], "--platform=") && len(fields) >= 3 {
			return fields[2]
		}
		return fields[1]
	}
	return ""
}

func TestFirstStageImage(t *testing.T) {
	for _, tc := range []struct{ contents, want string }{
		{"# FROM golang:1.26.1\n", ""},
		{"FROM golang:1.26.10 AS build\nFROM golang:1.26.1", "golang:1.26.10"},
		{"  from  --platform=$BUILDPLATFORM golang:1.26.1-alpine AS build\r\n", "golang:1.26.1-alpine"},
	} {
		if got := firstStageImage(tc.contents); got != tc.want {
			t.Errorf("firstStageImage(%q) = %q, want %q", tc.contents, got, tc.want)
		}
	}
}

func TestImageScansUseTheComposeOMEConfigImage(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	path := filepath.Join(".github", "workflows", "image-scan.yml")
	workflow := readRepoFile(t, repoRoot, path)
	if strings.Contains(workflow, "bitriver-live/ome-config:local") {
		t.Errorf("%s must not scan the retired local-only OME helper tag", path)
	}
	for _, required := range []string{
		"BITRIVER_OME_CONFIG_IMAGE_TAG=ci",
		"mapfile -t ome_config_images",
		`inventory="$RUNNER_TEMP/compose-images.txt"`,
		`grep -E '^ghcr\.io/prohibitedtv/bitriver-ome-config:' "$RUNNER_TEMP/compose-images.txt"`,
		"((${#ome_config_images[@]} != 1))",
		`"${ome_config_images[0]}"`,
	} {
		if !strings.Contains(workflow, required) {
			t.Errorf("%s missing Compose-derived OME scan invariant %q", path, required)
		}
	}

	if strings.Count(workflow, `done < "$RUNNER_TEMP/compose-images.txt"`) != 2 {
		t.Fatal("first-party and third-party scans must read the same Compose inventory")
	}
	ci := readRepoFile(t, repoRoot, filepath.Join(".github", "workflows", "ci.yml"))
	if !strings.Contains(ci, "uses: ./.github/workflows/image-scan.yml") {
		t.Fatal("CI must reuse the single image-scan workflow")
	}
}

func TestViewerImageStagesLocalDependencyBeforeCleanInstall(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	dockerfile := readRepoFile(t, repoRoot, filepath.Join("web", "viewer", "Dockerfile"))
	vendorCopy := strings.Index(dockerfile, "COPY vendor ./vendor")
	cleanInstall := strings.Index(dockerfile, "RUN npm ci")
	if vendorCopy == -1 || cleanInstall == -1 || vendorCopy > cleanInstall {
		t.Fatal("viewer image must stage local dependency adapters before npm ci")
	}
}

func TestQuickstartPullsOnlyMissingRenderedImages(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	quickstart := readRepoFile(t, repoRoot, filepath.Join("scripts", "test-quickstart.sh"))
	if strings.Contains(quickstart, "pull --ignore-buildable --policy missing") {
		t.Fatal("quickstart must not pull the non-buildable OME health sibling after building its shared helper image")
	}
	for _, required := range []string{
		"mapfile -t runtime_images",
		"config --images | sort -u",
		`docker image inspect "$image"`,
		`docker pull "$image"`,
	} {
		if !strings.Contains(quickstart, required) {
			t.Errorf("quickstart missing local-first runtime image invariant %q", required)
		}
	}
}

func TestProductionBuildsUseCompleteUpstreamModuleGraph(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	releaseWorkflow := readRepoFile(t, repoRoot, filepath.Join(".github", "workflows", "release.yml"))
	for _, required := range []string{
		"Prepare upstream production module graph",
		"go run ./cmd/tools/production-module",
		"go mod download -modfile=\"$PRODUCTION_MODFILE\" all",
		"go run ./cmd/tools/verify-production-binary",
		"--require-module github.com/jackc/pgx/v5",
	} {
		if !strings.Contains(releaseWorkflow, required) {
			t.Fatalf("release workflow missing production dependency invariant %q", required)
		}
	}

	installer := readRepoFile(t, repoRoot, filepath.Join("deploy", "install", "ubuntu.sh"))
	for _, required := range []string{
		"./scripts/check-go-toolchain.sh",
		"go run ./cmd/tools/production-module",
		"go mod download -modfile=\"$production_mod\" all",
		"verify-production-binary --require-module github.com/jackc/pgx/v5",
	} {
		if !strings.Contains(installer, required) {
			t.Fatalf("source installer missing production dependency invariant %q", required)
		}
	}

	refreshScript := readRepoFile(t, repoRoot, filepath.Join("scripts", "refresh-go-sum.sh"))
	if strings.Contains(refreshScript, "module bitriver-live-go-sum-sync") || strings.Contains(refreshScript, "github.com/jackc/pgx/v5 v") {
		t.Fatal("checksum refresh must derive dependencies from the production module helper, not duplicate versions")
	}
	if !strings.Contains(refreshScript, "go run ./cmd/tools/production-module") {
		t.Fatal("checksum refresh must use the production module helper")
	}
}

func TestArchitectureCheckDisablesVCSStamping(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	architectureCheck := readRepoFile(t, repoRoot, filepath.Join("scripts", "check-architecture-deps.sh"))
	if !strings.Contains(architectureCheck, "-buildvcs=false") {
		t.Fatal("architecture dependency check must disable VCS stamping for bounded mounted-workspace verification")
	}
}

func TestModelsImportCheckStaysInsideFirstPartyGoRoots(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	modelsCheck := readRepoFile(t, repoRoot, filepath.Join("scripts", "check-no-models-imports.sh"))
	if !strings.Contains(modelsCheck, "GO_ROOTS=(cmd internal scripts web)") {
		t.Fatal("models import check must scope recursive traversal to first-party Go roots")
	}
	if strings.Contains(modelsCheck, "find . -type f") {
		t.Fatal("models import check must not recursively traverse the entire workspace")
	}
}

func TestVerifyUsesBoundedFirstPartyGoRoots(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	verifyScript := readRepoFile(t, repoRoot, filepath.Join("scripts", "verify.sh"))
	for _, required := range []string{"./cmd/...", "./internal/...", "./scripts/...", "./web", "-buildvcs=false"} {
		if !strings.Contains(verifyScript, required) {
			t.Fatalf("verify script missing bounded Go test invariant %q", required)
		}
	}
	if strings.Contains(verifyScript, `go_test_packages="./..."`) {
		t.Fatal("verify script must not recursively discover packages across non-Go workspace trees")
	}
}

func TestViewerRuntimeBaselineIsAligned(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	viewerRoot := filepath.Join(repoRoot, "web", "viewer")

	if got := strings.TrimSpace(readRepoFile(t, viewerRoot, ".nvmrc")); got != nodeMajorVersion {
		t.Fatalf("viewer .nvmrc=%q, want %q", got, nodeMajorVersion)
	}

	packageJSON := readRepoFile(t, viewerRoot, "package.json")
	for _, required := range []string{
		`"node": ">=24 <25"`,
		`"npm": ">=11 <12"`,
		`"hls.js": "1.7.4"`,
		`"next": "16.5.3"`,
		`"ovenplayer": "0.10.55"`,
		`"react": "19.3.1"`,
		`"react-dom": "19.3.1"`,
		`"@testing-library/react": "16.3.3"`,
		`"@testing-library/user-event": "14.6.10"`,
		`"@types/node": "26.6.6"`,
		`"@types/react": "19.3.0"`,
		`"@types/react-dom": "19.3.0"`,
		`"eslint": "9.39.5"`,
		`"eslint-config-next": "16.5.3"`,
		`"jest": "30.5.2"`,
		`"jest-environment-jsdom": "30.5.2"`,
		`"ts-jest": "29.4.15"`,
		`"typescript": "6.0.3"`,
		`"postcss": "8.5.28"`,
		`"sharp": "0.35.6"`,
		`"source-map-js": "1.2.2"`,
		`"@parcel/watcher": false`,
		`"unrs-resolver": false`,
	} {
		if !strings.Contains(packageJSON, required) {
			t.Errorf("viewer package.json missing runtime invariant %q", required)
		}
	}

	jestConfig := readRepoFile(t, viewerRoot, "jest.config.js")
	if !strings.Contains(jestConfig, `modulePathIgnorePatterns: ["[/\\\\]\\.next[/\\\\]"]`) {
		t.Fatal("viewer Jest config must ignore generated .next modules on Windows and POSIX paths")
	}

	viewerDockerfile := readRepoFile(t, viewerRoot, "Dockerfile")
	if !strings.Contains(viewerDockerfile, "node:"+nodeMajorVersion+"-alpine") {
		t.Fatalf("viewer Dockerfile must use node:%s-alpine", nodeMajorVersion)
	}
	for _, removedRuntimeTool := range []string{
		"/usr/local/lib/node_modules/npm",
		"/usr/local/bin/npm",
		"/usr/local/bin/npx",
	} {
		if !strings.Contains(viewerDockerfile, "RUN rm -rf") ||
			!strings.Contains(viewerDockerfile, removedRuntimeTool) {
			t.Errorf("viewer production stage must remove unused runtime package-manager path %q", removedRuntimeTool)
		}
	}

	setupAction := readRepoFile(t, repoRoot, filepath.Join(".github", "actions", "setup-node-viewer", "action.yml"))
	if !strings.Contains(setupAction, "default: '"+nodeMajorVersion+"'") {
		t.Fatalf("viewer setup action must default to Node %s", nodeMajorVersion)
	}

	releaseWorkflow := readRepoFile(t, repoRoot, filepath.Join(".github", "workflows", "release.yml"))
	if !strings.Contains(releaseWorkflow, "node-version: "+nodeMajorVersion) &&
		!strings.Contains(releaseWorkflow, "node-version: '"+nodeMajorVersion+"'") {
		t.Fatalf("release workflow must use Node %s", nodeMajorVersion)
	}

	dockerignore := readRepoFile(t, viewerRoot, ".dockerignore")
	for _, excluded := range []string{"node_modules", ".next", "playwright-report", "test-results"} {
		if !strings.Contains(dockerignore, excluded) {
			t.Errorf("viewer .dockerignore must exclude %q", excluded)
		}
	}
}

func TestRootDockerignoreExcludesRuntimeMedia(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	dockerignore := readRepoFile(t, repoRoot, ".dockerignore")
	for _, excluded := range []string{
		"deploy/data/",
		"deploy/transcoder-data/",
		".gocache*/",
		"web/viewer/node_modules/",
		"web/viewer/.next/",
	} {
		if !strings.Contains(dockerignore, excluded) {
			t.Errorf("root .dockerignore must exclude runtime/build path %q", excluded)
		}
	}
}

func TestOfflineMirrorsDeclareCurrentMinimumGoVersion(t *testing.T) {
	repoRoot := filepath.Dir(mustGetwd(t))
	thirdPartyRoot := filepath.Join(repoRoot, "third_party")
	err := filepath.WalkDir(thirdPartyRoot, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Name() != "go.mod" {
			return nil
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !hasGoDirective(string(contents), goMinimumVersion) {
			t.Errorf("%s must declare go %s", path, goMinimumVersion)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk third_party modules: %v", err)
	}
}

func hasGoDirective(contents, version string) bool {
	normalized := strings.ReplaceAll(contents, "\r\n", "\n")
	return strings.Contains(normalized, "\ngo "+version+"\n")
}

func TestHasGoDirectiveAcceptsCommonLineEndings(t *testing.T) {
	for name, contents := range map[string]string{
		"LF":   "module example\n\ngo 1.26.0\n",
		"CRLF": "module example\r\n\r\ngo 1.26.0\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			if !hasGoDirective(contents, goMinimumVersion) {
				t.Fatalf("expected %s Go directive to match", name)
			}
		})
	}
}

func readRepoFile(t *testing.T, repoRoot, relativePath string) string {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(repoRoot, relativePath))
	if err != nil {
		t.Fatalf("read %s: %v", relativePath, err)
	}
	return string(contents)
}
