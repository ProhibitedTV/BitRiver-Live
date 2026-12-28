package scripts_test

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func testBash(t *testing.T) string {
	t.Helper()
	var candidates []string
	if configured := strings.TrimSpace(os.Getenv("BITRIVER_TEST_BASH")); configured != "" {
		candidates = append(candidates, configured)
	}
	if runtime.GOOS == "windows" {
		if programFiles := strings.TrimSpace(os.Getenv("ProgramFiles")); programFiles != "" {
			candidates = append(candidates,
				filepath.Join(programFiles, "Git", "bin", "bash.exe"),
				filepath.Join(programFiles, "Git", "usr", "bin", "bash.exe"),
			)
		}
		if programFilesX86 := strings.TrimSpace(os.Getenv("ProgramFiles(x86)")); programFilesX86 != "" {
			candidates = append(candidates,
				filepath.Join(programFilesX86, "Git", "bin", "bash.exe"),
				filepath.Join(programFilesX86, "Git", "usr", "bin", "bash.exe"),
			)
		}
	}
	if found, err := exec.LookPath("bash"); err == nil {
		candidates = append(candidates, found)
	}

	seen := make(map[string]struct{})
	var failures []string
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		candidate = filepath.Clean(candidate)
		if _, ok := seen[candidate]; ok {
			continue
		}
		seen[candidate] = struct{}{}
		if _, err := os.Stat(candidate); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", candidate, err))
			continue
		}
		cmd := exec.Command(candidate, "-lc", "printf ok")
		output, err := cmd.CombinedOutput()
		if err == nil && string(output) == "ok" {
			return candidate
		}
		failures = append(failures, fmt.Sprintf("%s: %v %q", candidate, err, output))
	}
	t.Skipf("usable bash not available for quickstart wrapper tests: %s", strings.Join(failures, "; "))
	return ""
}

func shellPath(path string) string {
	clean := filepath.ToSlash(path)
	if runtime.GOOS == "windows" && len(clean) >= 2 && clean[1] == ':' {
		drive := strings.ToLower(clean[:1])
		return "/" + drive + clean[2:]
	}
	return clean
}

func environmentWithout(keys ...string) []string {
	blocked := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		blocked[key] = struct{}{}
	}
	env := make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if _, found := blocked[key]; found {
			continue
		}
		env = append(env, entry)
	}
	return env
}

func copyQuickstartScripts(t *testing.T, repoRoot, tempDir string) string {
	t.Helper()
	scriptDir := filepath.Join(tempDir, "scripts")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatalf("create script dir: %v", err)
	}
	for _, name := range []string{"quickstart.sh", "check-go-toolchain.sh"} {
		source := filepath.Join(repoRoot, "scripts", name)
		destination := filepath.Join(scriptDir, name)
		contents, err := os.ReadFile(source)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		mode := os.FileMode(0o755)
		if name == "check-go-toolchain.sh" {
			// Git stores this helper without the executable bit.
			mode = 0o644
		}
		if err := os.WriteFile(destination, contents, mode); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return filepath.Join(scriptDir, "quickstart.sh")
}

func quickstartGoStub(cli string) []byte {
	return []byte(`#!/usr/bin/env bash
set -euo pipefail
if [[ "$*" == "env GOVERSION" ]]; then echo go` + goToolchainVersion + `; exit 0; fi
[[ $1 == build && $2 == -o && $4 == ./cmd/bitriver ]]
[[ $GOTOOLCHAIN == local && $GOPROXY == off && $GOSUMDB == off ]]
cat > "$3" <<'CLI'
#!/usr/bin/env bash
set -euo pipefail
` + cli + `
CLI
chmod +x "$3"
`)
}

func TestQuickstartDelegatesToCli(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)
	tempDir := t.TempDir()

	quickstartDst := copyQuickstartScripts(t, repoRoot, tempDir)
	if err := os.MkdirAll(filepath.Join(tempDir, "cmd", "bitriver"), 0o755); err != nil {
		t.Fatalf("create fake cli dir: %v", err)
	}

	logPath := filepath.Join(tempDir, "go-log.txt")
	stubBin := filepath.Join(tempDir, "bin")
	if err := os.MkdirAll(stubBin, 0o755); err != nil {
		t.Fatalf("create stub bin: %v", err)
	}
	goStubPath := filepath.Join(stubBin, "go")
	goStubBytes := quickstartGoStub(`printf '%s\n' "$GOPROXY" "$GOSUMDB" "$@" > "$GO_LOG"`)
	if err := os.WriteFile(goStubPath, goStubBytes, 0o755); err != nil {
		t.Fatalf("write go stub: %v", err)
	}

	bash := testBash(t)
	cmd := exec.Command(bash, shellPath(quickstartDst), "--env-file", "test setup.env", "--image-source", "build")
	cmd.Dir = tempDir
	cmd.Env = append(environmentWithout("GOPROXY", "GOSUMDB"),
		"GOPROXY=https://proxy.example.org", "GOSUMDB=sum.golang.org",
		fmt.Sprintf("PATH=%s:%s", shellPath(stubBin), os.Getenv("PATH")),
		fmt.Sprintf("BITRIVER_QUICKSTART_REPO_ROOT=%s", shellPath(tempDir)),
		fmt.Sprintf("GO_LOG=%s", shellPath(logPath)),
	)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stdout

	if err := cmd.Run(); err != nil {
		t.Fatalf("quickstart harness failed: %v\noutput:\n%s", err, stdout.String())
	}

	logContent, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read go log: %v", err)
	}
	line := strings.TrimSpace(string(logContent))
	if line != "https://proxy.example.org\nsum.golang.org\nquickstart\n--env-file\ntest setup.env\n--image-source\nbuild" {
		t.Fatalf("unexpected go invocation log: %s", line)
	}
}

func TestQuickstartFailsWhenCliSourcesMissing(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)
	tempDir := t.TempDir()

	quickstartDst := copyQuickstartScripts(t, repoRoot, tempDir)

	bash := testBash(t)
	cmd := exec.Command(bash, shellPath(quickstartDst))
	cmd.Dir = tempDir
	cmd.Env = append(os.Environ(), fmt.Sprintf("BITRIVER_QUICKSTART_REPO_ROOT=%s", shellPath(tempDir)))
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected quickstart to fail when cmd/bitriver is missing")
	}
	if !strings.Contains(string(output), "expected Go CLI sources") {
		t.Fatalf("expected missing source error, got:\n%s", output)
	}
}

func TestQuickstartOmeRenderingRunsByDefault(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	quickstartPath := filepath.Join(repoRoot, "scripts", "quickstart.sh")
	content, err := os.ReadFile(quickstartPath)
	if err != nil {
		t.Fatalf("read quickstart: %v", err)
	}

	if !strings.Contains(string(content), `"$build_dir/bitriver.exe" quickstart "$@"`) {
		t.Fatalf("quickstart Go CLI invocation not found in quickstart script")
	}
	for _, required := range []string{
		`env_file_declares_host_identity "$selected_env_file"`,
		`BITRIVER_HOST_UID="$(id -u)"`,
		`BITRIVER_HOST_GID="$(id -g)"`,
		`export BITRIVER_HOST_UID BITRIVER_HOST_GID`,
		`--env-file=*`,
	} {
		if !strings.Contains(string(content), required) {
			t.Fatalf("quickstart script missing Unix bind owner derivation %q", required)
		}
	}
}

func TestQuickstartSelectsHostIdentity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix host identity derivation is not active on Windows")
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	tests := []struct {
		name        string
		flagArgs    []string
		envName     string
		envContents string
		wantPattern string
	}{
		{
			name:        "preserve split flag",
			flagArgs:    []string{"--env-file", "operator.env"},
			envName:     "operator.env",
			envContents: "BITRIVER_HOST_UID=1234\nBITRIVER_HOST_GID=2345\n",
			wantPattern: `^unset:unset:quickstart`,
		},
		{
			name:        "preserve equals flag",
			flagArgs:    []string{"--env-file=operator.env"},
			envName:     "operator.env",
			envContents: "BITRIVER_HOST_UID=1234\nBITRIVER_HOST_GID=2345\n",
			wantPattern: `^unset:unset:quickstart`,
		},
		{
			name:        "derive for empty identity",
			flagArgs:    []string{"--env-file", "empty.env"},
			envName:     "empty.env",
			envContents: "BITRIVER_HOST_UID=\nBITRIVER_HOST_GID=\n",
			wantPattern: `^[0-9]+:[0-9]+:quickstart`,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			tempDir := t.TempDir()
			quickstartDst := copyQuickstartScripts(t, repoRoot, tempDir)
			if err := os.MkdirAll(filepath.Join(tempDir, "cmd", "bitriver"), 0o755); err != nil {
				t.Fatalf("create fake CLI dir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(tempDir, tc.envName), []byte(tc.envContents), 0o600); err != nil {
				t.Fatalf("write selected env: %v", err)
			}

			logPath := filepath.Join(tempDir, "go-log.txt")
			stubBin := filepath.Join(tempDir, "bin")
			if err := os.MkdirAll(stubBin, 0o755); err != nil {
				t.Fatalf("create stub bin: %v", err)
			}
			goStub := quickstartGoStub(`printf '%s:%s:%s\n' "${BITRIVER_HOST_UID-unset}" "${BITRIVER_HOST_GID-unset}" "$*" > "$GO_LOG"`)
			if err := os.WriteFile(filepath.Join(stubBin, "go"), goStub, 0o755); err != nil {
				t.Fatalf("write go stub: %v", err)
			}

			bash := testBash(t)
			cmd := exec.Command(bash, append([]string{shellPath(quickstartDst)}, tc.flagArgs...)...)
			cmd.Dir = tempDir
			cmd.Env = append(environmentWithout("BITRIVER_HOST_UID", "BITRIVER_HOST_GID"),
				fmt.Sprintf("PATH=%s:%s", shellPath(stubBin), os.Getenv("PATH")),
				fmt.Sprintf("BITRIVER_QUICKSTART_REPO_ROOT=%s", shellPath(tempDir)),
				fmt.Sprintf("GO_LOG=%s", shellPath(logPath)),
			)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("quickstart harness failed: %v\n%s", err, output)
			}

			logged, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("read go log: %v", err)
			}
			if matched, err := regexp.MatchString(tc.wantPattern, string(logged)); err != nil || !matched {
				t.Fatalf("wrapper selected unexpected host identity: %q (pattern %q, err %v)", logged, tc.wantPattern, err)
			}
		})
	}
}

func TestUnixWrapperStartUsesCliQuickstart(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	wrapperPath := filepath.Join(repoRoot, "scripts", "bitriver-live-wrapper.sh")
	content, err := os.ReadFile(wrapperPath)
	if err != nil {
		t.Fatalf("read wrapper: %v", err)
	}

	wrapper := string(content)
	if !strings.Contains(wrapper, `"$binary_path" quickstart --compose-file "$compose_file" --env-file "$env_file"`) {
		t.Fatalf("expected unix wrapper to invoke CLI quickstart with compose/env files")
	}
	if strings.Contains(wrapper, "compose_cmd up -d") {
		t.Fatalf("expected unix wrapper start path not to call docker compose up directly")
	}
	configRootDerivation := `BITRIVER_CONFIG_ROOT=$(CDPATH=; cd -- "$(dirname "$env_file")" && pwd -P)`
	if !strings.Contains(wrapper, configRootDerivation) {
		t.Fatalf("expected unix wrapper to derive the Compose config root from its selected env file")
	}
	if strings.Index(wrapper, configRootDerivation) < strings.Index(wrapper, `cp "$example_env" "$env_file"`) {
		t.Fatalf("unix wrapper must seed a first-run custom env path before resolving its parent directory")
	}
	for _, required := range []string{
		`BITRIVER_HOST_UID=$(id -u)`,
		`BITRIVER_HOST_GID=$(id -g)`,
		`export BITRIVER_HOST_UID`,
		`export BITRIVER_HOST_GID`,
	} {
		if !strings.Contains(wrapper, required) {
			t.Fatalf("expected unix wrapper to derive bind owner identity: missing %q", required)
		}
	}
}

func TestPowerShellWrapperStartUsesCliQuickstart(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	wrapperPath := filepath.Join(repoRoot, "scripts", "bitriver-live-wrapper.ps1")
	content, err := os.ReadFile(wrapperPath)
	if err != nil {
		t.Fatalf("read wrapper: %v", err)
	}

	wrapper := string(content)
	if !strings.Contains(wrapper, "& $binary quickstart --compose-file $composeFile --env-file $envFilePath") {
		t.Fatalf("expected PowerShell wrapper to invoke CLI quickstart with compose/env files")
	}
	if strings.Contains(wrapper, "Invoke-Compose up -d") {
		t.Fatalf("expected PowerShell wrapper start path not to call docker compose up directly")
	}
	if !strings.Contains(wrapper, `$env:BITRIVER_CONFIG_ROOT = Split-Path -Parent ([System.IO.Path]::GetFullPath($envFilePath))`) {
		t.Fatalf("expected PowerShell wrapper to derive the Compose config root from its selected env file")
	}
}

func TestPowerShellQuickstartPropagatesCliExitCodes(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	scriptPath := filepath.Join(repoRoot, "scripts", "quickstart.ps1")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read quickstart.ps1: %v", err)
	}

	script := string(content)
	if !strings.Contains(script, "$goPath = (Get-Command go -ErrorAction Stop).Source") {
		t.Fatalf("expected PowerShell quickstart wrapper to resolve the absolute go.exe path before launching the CLI")
	}
	if !strings.Contains(script, "SetEnvironmentVariable('GOTOOLCHAIN', 'local', 'Process')") {
		t.Fatalf("expected PowerShell quickstart wrapper to inspect and build with the installed local Go toolchain")
	}
	if !strings.Contains(script, "$buildOutput = @(& $goPath @buildArgs 2>&1)") {
		t.Fatalf("expected PowerShell quickstart wrapper to compile the CLI directly with the resolved go.exe path")
	}
	if !strings.Contains(script, "$cliOutput = @(& $tempBinary @CliArgs 2>&1)") {
		t.Fatalf("expected PowerShell quickstart wrapper to invoke the compiled CLI without leaking build-only Go environment settings")
	}
	if !strings.Contains(script, "& $tempBinary @CliArgs 2>&1 | ForEach-Object { Write-Host $_ }") {
		t.Fatal("normal startup should stream progress while Docker builds")
	}
	if !strings.Contains(script, "$processGOCACHE = [System.Environment]::GetEnvironmentVariable('GOCACHE', 'Process')") {
		t.Fatalf("expected PowerShell quickstart wrapper to capture the process GOCACHE value before launching the CLI")
	}
	if !strings.Contains(script, "bitriver-live-go-build-cache") {
		t.Fatalf("expected PowerShell quickstart wrapper to provide a writable fallback GOCACHE location")
	}
	if !strings.Contains(script, "SetEnvironmentVariable('GOCACHE', $goCacheRoot, 'Process')") {
		t.Fatalf("expected PowerShell quickstart wrapper to set GOCACHE before launching the CLI")
	}
	if !strings.Contains(script, "$env:GOCACHE = $processGOCACHE") {
		t.Fatalf("expected PowerShell quickstart wrapper to restore the original GOCACHE value after compiling the CLI")
	}
	if !strings.Contains(script, "$env:GOPROXY = $processGOPROXY") {
		t.Fatalf("expected PowerShell quickstart wrapper to restore GOPROXY before running Docker-backed CLI stages")
	}
	if strings.Contains(script, "SetEnvironmentVariable('PATH', $null, 'Process')") {
		t.Fatalf("expected PowerShell quickstart wrapper not to clear PATH after setting Path on case-insensitive Windows")
	}
	if !strings.Contains(script, "$exitCode = $LASTEXITCODE") {
		t.Fatalf("expected PowerShell quickstart wrapper to inspect the child process exit code")
	}
	if !strings.Contains(script, "flag: help requested") {
		t.Fatalf("expected PowerShell quickstart wrapper to allow the validate-only help path")
	}
	if !strings.Contains(script, "exit $exitCode") {
		t.Fatalf("expected PowerShell quickstart wrapper to return non-zero CLI exit codes")
	}
}

func TestWindowsDockerDesktopProofUsesCanonicalQuickstart(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	scriptPath := filepath.Join(repoRoot, "scripts", "verify-windows-docker.ps1")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read verify-windows-docker.ps1: %v", err)
	}

	script := string(content)
	for _, expected := range []string{
		"docker' -Arguments @('version', '--format', '{{.Server.Os}}|{{.Server.Arch}}|{{.Server.Version}}')",
		"docker' -Arguments @('info', '--format', '{{.OperatingSystem}}|{{.OSType}}|{{.Architecture}}')",
		"'compose', '--env-file', $envPath, '-f', $composePath, 'config', '--quiet'",
		"$runtimeEnvPath = New-EvaluationEnvFile -SourcePath $envPath",
		"$env:BITRIVER_SRS_PUBLIC_RTMP_BASE_URL = $previousPublicRTMP",
		"$env:BITRIVER_OME_PUBLIC_LLHLS_BASE_URL = $previousPublicLLHLS",
		"$env:BITRIVER_LIVE_MODE = $previousMode",
		"SetEnvironmentVariable('GOTOOLCHAIN', 'local', 'Process')",
		"& $quickstartPath --env-file $runtimeEnvPath --compose-file $composePath --image-source build",
		".Replace($runtimeEnvPath, $envPath)",
		"env admin --env-file `\"$envPath`\" --show-password",
		"'BITRIVER_OME_CONFIG_IMAGE_DIGEST'",
		"@('/healthz', '/readyz', '/viewer', '/admin')",
		"Stop and keep data (PowerShell): docker compose --env-file `\"$envPath`\" -f `\"$composePath`\" down",
	} {
		if !strings.Contains(script, expected) {
			t.Fatalf("expected Windows Docker Desktop proof script to contain %q", expected)
		}
	}
	start := strings.Index(script, "if ($Start) {")
	initialize := strings.Index(script, "& go run ./cmd/bitriver env init --env-file $envPath --example $examplePath")
	validate := strings.Index(script, "'compose', '--env-file', $envPath, '-f', $composePath, 'config', '--quiet'")
	if start < 0 || initialize < start || initialize > validate || !strings.Contains(script, "if ($envPath -eq $defaultEnv)") || !strings.Contains(script, "$saved -ceq $sample") {
		t.Fatal("Windows first run must only initialize the default environment on -Start, before validation")
	}
	if strings.Contains(script, "docker compose up") {
		t.Fatal("expected Windows proof script to delegate startup to the canonical quickstart instead of duplicating Compose orchestration")
	}
}

func TestWorkflowComposeFixturesIncludePublicMediaURLs(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)
	assignments := []string{
		"BITRIVER_SRS_PUBLIC_RTMP_BASE_URL=rtmp://example.com/live",
		"BITRIVER_OME_PUBLIC_LLHLS_BASE_URL=https://example.com/live",
	}
	for _, relativePath := range []string{
		filepath.Join(".github", "workflows", "image-scan.yml"),
	} {
		contents, readErr := os.ReadFile(filepath.Join(repoRoot, relativePath))
		if readErr != nil {
			t.Fatalf("read %s: %v", relativePath, readErr)
		}
		workflow := string(contents)
		for _, assignment := range assignments {
			if !strings.Contains(workflow, assignment) {
				t.Fatalf("%s must include %q in its Compose fixture", relativePath, assignment)
			}
		}
	}

	releasePath := filepath.Join(repoRoot, ".github", "workflows", "release.yml")
	releaseContents, err := os.ReadFile(releasePath)
	if err != nil {
		t.Fatalf("read release workflow: %v", err)
	}
	if !strings.Contains(string(releaseContents), "prepare_release_candidate.py env") {
		t.Fatal("release workflow must prepare its job-local media URL contract")
	}
	candidateHelper, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "prepare_release_candidate.py"))
	if err != nil {
		t.Fatalf("read release candidate helper: %v", err)
	}
	for _, assignment := range []string{
		`"BITRIVER_SRS_PUBLIC_RTMP_BASE_URL": "rtmp://localhost:1935/live"`,
		`"BITRIVER_OME_PUBLIC_LLHLS_BASE_URL": "http://localhost:18080/live"`,
	} {
		if !strings.Contains(string(candidateHelper), assignment) {
			t.Fatalf("release candidate helper must include %q", assignment)
		}
	}
}

func TestTranscoderPublicNginxMapsDocumentedHLSPrefix(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)
	paths := []string{
		filepath.Join(repoRoot, "deploy", "nginx", "transcoder-public.conf"),
		filepath.Join(repoRoot, "deploy", "helm", "bitriver-live", "files", "transcoder-public.conf"),
	}
	for _, path := range paths {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		config := string(contents)
		if !strings.Contains(config, "location /hls/") || !strings.Contains(config, "alias /work/public/") {
			t.Fatalf("%s must map the documented /hls public base to /work/public", path)
		}
	}
}

func TestOmeLLHLSPublisherAllowsBrowserPlayback(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)
	paths := []string{
		filepath.Join(repoRoot, "deploy", "ome", "Server.xml"),
		filepath.Join(repoRoot, "deploy", "ome", "Server.generated.xml"),
		filepath.Join(repoRoot, "deploy", "helm", "bitriver-live", "templates", "configmap-ome.yaml"),
	}
	llhlsCORS := regexp.MustCompile(`(?s)<LLHLS>\s*<ChunkDuration>[^<]+</ChunkDuration>.*?<CrossDomains>\s*<Url>\*</Url>\s*</CrossDomains>\s*</LLHLS>`)
	for _, path := range paths {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if !llhlsCORS.Match(contents) {
			t.Fatalf("%s must allow browser CORS on the application LL-HLS publisher", path)
		}
	}
}

func TestComposeMountsOmeConfigByDefault(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	composePath := filepath.Join(repoRoot, "deploy", "docker-compose.yml")
	content, err := os.ReadFile(composePath)
	if err != nil {
		t.Fatalf("read compose: %v", err)
	}

	if !strings.Contains(string(content), "Server.generated.xml") {
		t.Fatalf("base compose file should mount generated OME Server.xml by default")
	}
	if !strings.Contains(string(content), "BITRIVER_OME_LLHLS_ORIGIN: ${BITRIVER_OME_LLHLS_ORIGIN:-http://ome:${BITRIVER_OME_LLHLS_PORT:-8080}}") {
		t.Fatalf("base compose file should route same-origin /live playback to the internal OME LL-HLS listener")
	}
	if !strings.Contains(string(content), "BITRIVER_TRANSCODE_LADDER: ${BITRIVER_TRANSCODE_LADDER:-}") {
		t.Fatalf("base compose file should pass the configured rendition ladder into the API container")
	}
	if !strings.Contains(string(content), "${BITRIVER_IMAGE_NAMESPACE:-ghcr.io/prohibitedtv}/bitriver-live:") {
		t.Fatalf("base compose file should use the owned, overridable official image namespace")
	}
	compose := strings.ReplaceAll(string(content), "\r\n", "\n")
	configRootRW := `- "${BITRIVER_CONFIG_ROOT:-..}:/etc/bitriver-live"`
	configRootRO := `- "${BITRIVER_CONFIG_ROOT:-..}:/etc/bitriver-live:ro"`
	if got := strings.Count(compose, configRootRW); got != 2 {
		t.Fatalf("base compose should mount the config root writable into exactly two renderers, got %d", got)
	}
	if got := strings.Count(compose, configRootRO); got != 1 {
		t.Fatalf("base compose should mount the config root read-only into the token verifier, got %d", got)
	}
	if got := strings.Count(compose, `- ..:/workspace:ro`); got != 3 {
		t.Fatalf("base compose should mount release assets read-only into all three config helpers, got %d", got)
	}
	for _, required := range []string{
		`user: "${BITRIVER_HOST_UID:-0}:${BITRIVER_HOST_GID:-0}"`,
		`user: "${BITRIVER_HOST_UID:-65532}:${BITRIVER_HOST_GID:-65532}"`,
		`user: "${BITRIVER_HOST_UID:-10001}:${BITRIVER_HOST_GID:-10001}"`,
		`group_add:
      - "${BITRIVER_HOST_GID:-0}"`,
		`REPO_ROOT=/workspace OUTPUT_FILE=/etc/bitriver-live/deploy/srs/conf/srs.generated.conf exec bash /tmp/render-srs-config.sh`,
		`"--output", "/etc/bitriver-live/deploy/ome/Server.generated.xml"`,
		`"--config", "/etc/bitriver-live/deploy/ome/Server.generated.xml"`,
	} {
		if !strings.Contains(compose, required) {
			t.Fatalf("base compose missing bind-owner invariant %q", required)
		}
	}
	for _, forbidden := range []string{
		`OUTPUT_FILE=/workspace/`,
		`"--output", "/workspace/`,
		`"--config", "/workspace/deploy/ome/Server.generated.xml"`,
	} {
		if strings.Contains(compose, forbidden) {
			t.Fatalf("config helpers must not write or verify generated output through read-only workspace path %q", forbidden)
		}
	}
	if got := strings.Count(compose, `user: "${BITRIVER_HOST_UID:-0}:${BITRIVER_HOST_GID:-0}"`); got != 3 {
		t.Fatalf("exactly three config helpers should run as the selected bind owner, got %d", got)
	}
	for _, boundary := range [][2]string{
		{"srs-config", "ome-config"},
		{"ome-config", "ome-health-token-check"},
		{"ome-health-token-check", "ome"},
	} {
		start := strings.Index(compose, "\n  "+boundary[0]+":\n")
		end := strings.Index(compose, "\n  "+boundary[1]+":\n")
		if start == -1 || end == -1 || end <= start {
			t.Fatalf("config helper boundaries missing for %s", boundary[0])
		}
		section := compose[start:end]
		if !strings.Contains(section, "read_only: true") || !strings.Contains(section, `- ..:/workspace:ro`) {
			t.Fatalf("%s must keep its root and release assets read-only", boundary[0])
		}
	}
	envExample, err := os.ReadFile(filepath.Join(repoRoot, "deploy", ".env.example"))
	if err != nil {
		t.Fatalf("read env example: %v", err)
	}
	if !strings.Contains(string(envExample), "BITRIVER_CONFIG_ROOT=..") {
		t.Fatalf("source checkout config root should default to the repository root")
	}
	for _, required := range []string{"BITRIVER_HOST_UID=", "BITRIVER_HOST_GID="} {
		if !strings.Contains(string(envExample), required) {
			t.Fatalf("env example missing optional managed bind owner %q", required)
		}
	}

	installerBytes, err := os.ReadFile(filepath.Join(repoRoot, "deploy", "install", "compose-host.sh"))
	if err != nil {
		t.Fatalf("read Compose host installer: %v", err)
	}
	installer := strings.ReplaceAll(string(installerBytes), "\r\n", "\n")
	for _, required := range []string{
		`ome_config_file="$config_dir/deploy/ome/Server.generated.xml"`,
		`srs_config_file="$config_dir/deploy/srs/conf/srs.generated.conf"`,
		`legacy_ome_config_file="$config_dir/Server.generated.xml"`,
		`legacy_srs_config_file="$config_dir/srs.generated.conf"`,
		`migrate_generated_config OME`,
		`migrate_generated_config SRS`,
		`has divergent legacy and canonical files`,
		`chmod 0600 "$env_file"`,
		`chmod 0640 "$ome_config_file" "$srs_config_file"`,
	} {
		if !strings.Contains(installer, required) {
			t.Fatalf("Compose host installer missing generated-config migration invariant %q", required)
		}
	}
	migrateIndex := strings.Index(installer, "migrate_generated_config OME")
	stageIndex := strings.Index(installer, `bash "$source_root/scripts/stage-release-assets.sh"`)
	if migrateIndex == -1 || stageIndex == -1 || migrateIndex >= stageIndex {
		t.Fatal("generated-config conflict validation must finish before new program assets are staged")
	}
	srsRendererBytes, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "render-srs-config.sh"))
	if err != nil {
		t.Fatalf("read SRS renderer: %v", err)
	}
	if !strings.Contains(string(srsRendererBytes), `chmod 0640 "$OUTPUT_FILE"`) {
		t.Fatal("SRS renderer must create secret-bearing generated output with private mode")
	}
	omeRendererBytes, err := os.ReadFile(filepath.Join(repoRoot, "cmd", "bitriver", "ome_render.go"))
	if err != nil {
		t.Fatalf("read OME renderer: %v", err)
	}
	if !strings.Contains(string(omeRendererBytes), "os.WriteFile(cfg.OutputPath, []byte(replaced), 0o640)") ||
		!strings.Contains(string(omeRendererBytes), "os.Chmod(cfg.OutputPath, 0o640)") {
		t.Fatal("OME renderer must create secret-bearing generated output with private mode")
	}
}

func TestQuickstartSmokePreservesContainerEnvironmentPathsOnWindows(t *testing.T) {
	content, err := os.ReadFile("test-quickstart.sh")
	if err != nil {
		t.Fatalf("read quickstart smoke script: %v", err)
	}
	script := string(content)
	if !strings.Contains(script, `[[ "${OSTYPE:-}" == msys* || "${OSTYPE:-}" == cygwin* ]]`) {
		t.Fatal("quickstart smoke should detect Git Bash and Cygwin before native Docker invocations")
	}
	if !strings.Contains(script, `export MSYS2_ENV_CONV_EXCL="*"`) {
		t.Fatal("quickstart smoke should preserve container paths such as /healthz in Compose environment values")
	}
	if strings.Contains(script, `export MSYS2_ARG_CONV_EXCL="*"`) || strings.Contains(script, `export MSYS_NO_PATHCONV=1`) {
		t.Fatal("quickstart smoke must retain argument conversion for native Docker temp-file paths")
	}
	linuxOverride := extractSection(script, `cat >"$COMPOSE_SMOKE_OVERRIDE" <<YAML`, "\nYAML\nelse")
	if linuxOverride == "" {
		t.Fatal("expected Linux quickstart smoke override")
	}
	for _, required := range []string{
		`srs:
    group_add:
      - "${host_gid}"`,
		`ome:
    group_add:
      - "${host_gid}"`,
	} {
		if !strings.Contains(linuxOverride, required) {
			t.Fatalf("Linux smoke must give the media consumers the renderer group: missing %q", required)
		}
	}
	if strings.Contains(linuxOverride, `transcoder:
    user:`) {
		t.Fatal("Linux smoke must retain the transcoder image UID for its isolated named /work volume")
	}
	if !strings.Contains(linuxOverride, `transcoder:
    volumes:
      - bitriver-smoke-transcoder:/work`) {
		t.Fatal("Linux smoke should mount the isolated media volume without replacing the transcoder image user")
	}
	if strings.Contains(script, "\n    docker inspect \"$container_id\"\n") {
		t.Fatal("quickstart health diagnostics must not dump container configuration or environment values")
	}
	if !strings.Contains(script, "error={{json .State.Error}}") {
		t.Fatal("quickstart health diagnostics should retain a state-only container error summary")
	}
}

func TestProductionGoldenPathWorkflowOwnsRealComposeLifecycle(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	read := func(path string) string {
		t.Helper()
		content, readErr := os.ReadFile(filepath.Join(repoRoot, path))
		if readErr != nil {
			t.Fatalf("read %s: %v", path, readErr)
		}
		return string(content)
	}

	compatibilityEntrypoint := read("scripts/test-ingest-e2e.sh")
	if strings.Contains(compatibilityEntrypoint, "go test ./internal/storage") {
		t.Fatal("ingest E2E compatibility entrypoint must not claim a storage-only test as product acceptance")
	}
	for _, required := range []string{
		"test-production-golden-path.sh",
		"--stack quickstart",
		"--client",
		"BITRIVER_GOLDEN_PATH_ARTIFACT_DIR",
	} {
		if !strings.Contains(compatibilityEntrypoint, required) {
			t.Fatalf("ingest E2E compatibility entrypoint missing %q", required)
		}
	}

	storageGuard := read("scripts/test-ingest-storage.sh")
	if !strings.Contains(storageGuard, "go test ./internal/storage") || !strings.Contains(storageGuard, "TestIngestPipelineEndToEnd") {
		t.Fatal("cheap storage/controller ingest guard should remain separately callable")
	}

	workflow := read(".github/workflows/ingest-e2e.yml")
	for _, required := range []string{
		"name: Production golden path",
		"timeout-minutes: 30",
		"run: ./scripts/test-production-golden-path.sh --stack quickstart --client docker",
		"production-golden-path.json",
		"if: always()",
		"actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9",
	} {
		if !strings.Contains(workflow, required) {
			t.Fatalf("production golden-path workflow missing %q", required)
		}
	}

	testAll := read("scripts/test-all.sh")
	if !strings.Contains(testAll, "BITRIVER_TEST_ALL_PRODUCTION_GOLDEN_PATH") {
		t.Fatal("test-all should expose an accurately named production golden-path control")
	}
	if !strings.Contains(testAll, `skip_step "Quickstart smoke" "the production golden path owns the same canonical quickstart lifecycle."`) {
		t.Fatal("test-all should avoid a duplicate quickstart when the product gate is enabled")
	}
}

func TestQuickstartSmokeGeneratedEnvUsesNonDefaultHostPort(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	scriptPath := filepath.Join(repoRoot, "scripts", "test-quickstart.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read test-quickstart: %v", err)
	}

	script := string(content)
	envSection := extractSection(script, `cat >"$ENV_FILE" <<'ENV'`, "\nENV\nfi")
	if envSection == "" {
		t.Fatalf("expected generated env heredoc in test-quickstart.sh")
	}
	if strings.Contains(envSection, "BITRIVER_LIVE_PORT=8080") {
		t.Fatalf("generated smoke env should avoid publishing the API on common host port 8080")
	}
	if !strings.Contains(envSection, "BITRIVER_LIVE_PORT=18080") {
		t.Fatalf("generated smoke env should publish the API on host port 18080")
	}
	if !strings.Contains(envSection, "BITRIVER_LIVE_ADDR=:8080") {
		t.Fatalf("generated smoke env should keep the API listening on container port 8080")
	}
	if !strings.Contains(envSection, "NEXT_PUBLIC_VIEWER_URL=http://localhost:18080/viewer") {
		t.Fatalf("generated smoke viewer URL should follow the smoke host API port")
	}
	if !strings.Contains(script, `grep_healthcheck "bitriver-live" "http://localhost:8080/healthz"`) {
		t.Fatalf("compose healthcheck validation should continue to assert the in-container API port")
	}
}

func TestQuickstartSmokeSuppliesPublicMediaDefaultsForExistingEnv(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	content, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "test-quickstart.sh"))
	if err != nil {
		t.Fatalf("read test-quickstart: %v", err)
	}

	script := string(content)
	for _, required := range []string{
		`export BITRIVER_SRS_PUBLIC_RTMP_BASE_URL="${BITRIVER_SRS_PUBLIC_RTMP_BASE_URL:-rtmp://localhost:1935/live}"`,
		`export BITRIVER_OME_PUBLIC_LLHLS_BASE_URL="${BITRIVER_OME_PUBLIC_LLHLS_BASE_URL:-http://localhost:18080/live}"`,
		`export BITRIVER_TRANSCODER_PUBLIC_BASE_URL="${BITRIVER_TRANSCODER_PUBLIC_BASE_URL:-http://localhost:9080/hls}"`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("quickstart smoke must supply missing public media value %q when reusing an existing env", required)
		}
	}
}

func TestQuickstartSmokeSupportsExplicitPullProductionMode(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	content, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "test-quickstart.sh"))
	if err != nil {
		t.Fatalf("read test-quickstart: %v", err)
	}
	script := string(content)
	for _, required := range []string{
		`ENV_FILE="${BITRIVER_SMOKE_ENV_FILE:-$REPO_ROOT/.env}"`,
		`SMOKE_IMAGE_SOURCE="${BITRIVER_SMOKE_IMAGE_SOURCE:-build}"`,
		`SMOKE_LIVE_MODE="${BITRIVER_SMOKE_LIVE_MODE:-development}"`,
		`build|pull)`,
		`pull-mode quickstart smoke requires BITRIVER_SMOKE_ENV_FILE`,
		`"$SCRIPT_DIR/require-image-digests.sh" --env-file "$ENV_FILE"`,
		`docker compose --env-file "$ENV_FILE" "${COMPOSE_RUNTIME_ARGS[@]}" pull ome-config`,
		`Pull-only smoke selected; no Compose image builds are permitted.`,
		`export BITRIVER_LIVE_MODE="$SMOKE_LIVE_MODE"`,
		`export BITRIVER_SRS_IMAGE_DIGEST=""`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("pull-mode quickstart contract missing %q", required)
		}
	}
	if strings.Contains(script, "SMOKE_IMAGE_SOURCE=pull") || strings.Contains(script, "SMOKE_LIVE_MODE=production") {
		t.Fatal("source quickstart must retain build/development defaults unless release validation opts into pull/production")
	}
	buildStart := strings.Index(script, `apply_smoke_mode_overrides() {`)
	if buildStart == -1 {
		t.Fatal("smoke-mode override function not found")
	}
	buildEnd := strings.Index(script[buildStart:], "\n}")
	if buildEnd == -1 || !strings.Contains(script[buildStart:buildStart+buildEnd], `export BITRIVER_SRS_IMAGE_DIGEST=""`) {
		t.Fatal("build-mode smoke must clear the digest from its buildable SRS output tag without weakening pull mode")
	}
	if count := strings.Count(script, "apply_smoke_mode_overrides"); count != 3 {
		t.Fatalf("smoke-mode overrides must be defined once and applied before rendering plus after env sourcing; got %d references", count)
	}
}

func TestQuickstartSmokeUsesNetworkOnlyForContainerDependencyBuilds(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	content, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "test-quickstart.sh"))
	if err != nil {
		t.Fatalf("read test-quickstart: %v", err)
	}
	script := string(content)

	for _, required := range []string{
		`DOCKER_BUILD_GOPROXY="${BITRIVER_DOCKER_GOPROXY:-https://proxy.golang.org,direct}"`,
		`DOCKER_BUILD_GOSUMDB="${BITRIVER_DOCKER_GOSUMDB:-sum.golang.org}"`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("quickstart container build network contract missing %q", required)
		}
	}
	if count := strings.Count(script, `GOPROXY="$DOCKER_BUILD_GOPROXY"`); count != 2 {
		t.Fatalf("quickstart container build GOPROXY application count=%d, want 2", count)
	}
	if count := strings.Count(script, `GOSUMDB="$DOCKER_BUILD_GOSUMDB"`); count != 2 {
		t.Fatalf("quickstart container build GOSUMDB application count=%d, want 2", count)
	}
}

func TestQuickstartSmokeBridgesExternalEnvWithoutReplacingOperatorConfig(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	content, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "test-quickstart.sh"))
	if err != nil {
		t.Fatalf("read test-quickstart: %v", err)
	}
	script := string(content)
	for _, required := range []string{
		`ROOT_ENV_FILE="$REPO_ROOT/.env"`,
		"CREATED_ROOT_ENV_BRIDGE=false",
		`if [[ "$ENV_FILE" != "$ROOT_ENV_FILE" ]]; then`,
		`if ! cmp -s "$ENV_FILE" "$ROOT_ENV_FILE"; then`,
		"explicit smoke env cannot replace an existing operator-owned root .env",
		`cp "$ENV_FILE" "$ROOT_ENV_FILE"`,
		`chmod 600 "$ROOT_ENV_FILE"`,
		"CREATED_ROOT_ENV_BRIDGE=true",
		`if [ "$CREATED_ROOT_ENV_BRIDGE" = true ]; then`,
		`rm -f "$ROOT_ENV_FILE"`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("quickstart external-env bridge missing %q", required)
		}
	}
}

func TestViewerAndRedisCredentialBoundaries(t *testing.T) {
	root := filepath.Dir(mustGetwd(t))
	compose := strings.ReplaceAll(readRepoFile(t, root, "deploy/docker-compose.yml"), "\r\n", "\n")
	_, services, found := strings.Cut(compose, "\n  viewer:\n")
	viewer, rest, redisFound := strings.Cut(services, "\n  redis:\n")
	redis, _, endFound := strings.Cut(rest, "\n  postgres:\n")
	if !found || !redisFound || !endFound {
		t.Fatal("missing viewer or Redis service")
	}
	if strings.Contains(viewer, "env_file:") || strings.Contains(viewer, "<<:") {
		t.Fatal("viewer must use explicit environment settings")
	}
	env, _, _ := strings.Cut(viewer, "\n    expose:")
	_, env, _ = strings.Cut(env, "\n    environment:\n")
	var names []string
	for _, line := range strings.Split(env, "\n") {
		name, _, _ := strings.Cut(strings.TrimSpace(line), ":")
		names = append(names, name)
	}
	slices.Sort(names)
	if strings.Join(names, " ") != "HOSTNAME NEXT_PUBLIC_API_BASE_URL NEXT_PUBLIC_VIEWER_URL NEXT_VIEWER_BASE_PATH NODE_ENV PORT" {
		t.Fatalf("unexpected viewer environment keys %v", names)
	}
	helm := readRepoFile(t, root, "deploy/helm/bitriver-live/templates/deployment-redis.yaml")
	for name, service := range map[string]string{"Compose": redis, "Helm": helm} {
		for _, expected := range []string{"REDISCLI_AUTH", "docker-entrypoint.sh redis-server - ", "redis-cli ping | grep -qx PONG"} {
			if !strings.Contains(service, expected) {
				t.Errorf("%s Redis missing %q", name, expected)
			}
		}
		if strings.Contains(service, "--requirepass") || strings.Contains(service, " -a ") || strings.Count(service, "BITRIVER_REDIS_PASSWORD") != 1 {
			t.Errorf("%s must only reference the Redis password in the environment binding", name)
		}
	}
}

func TestComposeOMEHealthcheckUsesUnauthenticatedRootEndpoint(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	composePath := filepath.Join(repoRoot, "deploy", "docker-compose.yml")
	content, err := os.ReadFile(composePath)
	if err != nil {
		t.Fatalf("read compose: %v", err)
	}

	compose := string(content)
	if !strings.Contains(compose, `http://localhost:${BITRIVER_OME_HTTP_PORT:-8081}/`) {
		t.Fatalf("expected OME healthcheck to probe unauthenticated root endpoint")
	}
	if strings.Contains(compose, `/v1/health`) {
		t.Fatalf("expected OME healthcheck not to probe authenticated /v1/health endpoint")
	}
	if strings.Contains(compose, `Authorization: Bearer $$token`) {
		t.Fatalf("expected OME healthcheck to avoid auth headers when using public liveness endpoint")
	}
}

func TestSRSHealthProbesWorkWithThePinnedUpstreamImage(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	compose := strings.ReplaceAll(
		readRepoFile(t, repoRoot, filepath.Join("deploy", "docker-compose.yml")),
		"\r\n",
		"\n",
	)
	srsStart := strings.Index(compose, "\n  srs:\n")
	srsAPIStart := strings.Index(compose, "\n  srs-api:\n")
	if srsStart == -1 || srsAPIStart == -1 || srsAPIStart <= srsStart {
		t.Fatal("canonical Compose SRS service boundaries not found")
	}
	srsService := compose[srsStart:srsAPIStart]
	for _, required := range []string{
		`- "/bin/bash"`,
		"/dev/tcp/127.0.0.1/1985",
		"GET /api/v1/versions HTTP/1.0",
		`test "$$status" = "200"`,
	} {
		if !strings.Contains(srsService, required) {
			t.Fatalf("Compose SRS healthcheck missing upstream-image invariant %q", required)
		}
	}
	if strings.Contains(srsService, "curl") || strings.Contains(srsService, "wget") {
		t.Fatal("pull-only SRS healthcheck must not require tools absent from the pinned upstream image")
	}

	helm := strings.ReplaceAll(
		readRepoFile(t, repoRoot, filepath.Join(
			"deploy",
			"helm",
			"bitriver-live",
			"templates",
			"deployment-srs.yaml",
		)),
		"\r\n",
		"\n",
	)
	for _, required := range []string{
		"- /bin/bash",
		"/dev/tcp/127.0.0.1/1985",
		"GET /api/v1/versions HTTP/1.0",
		`test "$status" = "200"`,
	} {
		if !strings.Contains(helm, required) {
			t.Fatalf("Helm SRS healthcheck missing upstream-image invariant %q", required)
		}
	}
	if strings.Count(helm, "/dev/tcp/127.0.0.1/1985") != 2 {
		t.Fatal("Helm SRS liveness and readiness probes must share the curl-free check")
	}
	if strings.Contains(helm, "curl") || strings.Contains(helm, "wget") {
		t.Fatal("Helm SRS probes must not require tools absent from the pinned upstream image")
	}
}

func TestDockerfileUsesVerifiedProductionModuleGraph(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	dockerfilePath := filepath.Join(repoRoot, "Dockerfile")
	content, err := os.ReadFile(dockerfilePath)
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}

	dockerfile := string(content)
	if strings.Contains(dockerfile, "go mod edit -dropreplace=") {
		t.Fatal("production dependency policy must not use a hand-maintained replacement list")
	}
	for _, required := range []string{
		"go run ./cmd/tools/production-module --output go.production.mod",
		"go mod download -modfile=go.production.mod all",
		"GOFLAGS=\"-buildvcs=false -modfile=/src/go.production.mod\" ./scripts/check-postgres-pgx.sh postgres",
		"go run ./cmd/tools/verify-production-binary --require-module github.com/jackc/pgx/v5 /out/bitriver-live",
	} {
		if !strings.Contains(dockerfile, required) {
			t.Fatalf("expected production Dockerfile invariant %q", required)
		}
	}
}

func TestOmeConfigRenderingOmitsUnsupportedRootBindHostTags(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	envContents := strings.Join([]string{
		"BITRIVER_OME_BIND=0.0.0.0",
		"BITRIVER_OME_IP=0.0.0.0",
		"BITRIVER_OME_SERVER_PORT=8081",
		"BITRIVER_OME_SERVER_TLS_PORT=8082",
		"BITRIVER_OME_USERNAME=admin",
		"BITRIVER_OME_PASSWORD=password",
		"BITRIVER_OME_API_TOKEN=token",
		"BITRIVER_OME_TCP_RELAY=*:3478",
		"BITRIVER_OME_ICE_CANDIDATE=*:10000-10009/udp",
		"BITRIVER_OME_IMAGE_TAG=0.16.0",
	}, "\n")
	output := renderOMEConfig(t, repoRoot, envContents)

	contents := string(output)
	if strings.Contains(contents, "<Application><Outputs>") || strings.Contains(contents, "<Outputs>") {
		t.Fatalf("expected rendered config to define output profiles directly under <Application><OutputProfiles>, got:\n%s", contents)
	}
	if !strings.Contains(contents, "<Application>") || !strings.Contains(contents, "<OutputProfiles>") {
		t.Fatalf("expected rendered config to include direct <Application><OutputProfiles>, got:\n%s", contents)
	}
	if regexp.MustCompile(`(?s)<Application\b[^>]*>\s*<LLHLS\b`).MatchString(contents) {
		t.Fatalf("expected rendered config to avoid deprecated <Application><LLHLS>, got:\n%s", contents)
	}
	if strings.Contains(contents, "<OutputStreams>") {
		t.Fatalf("expected rendered config to avoid deprecated <OutputStreams> wrapper, got:\n%s", contents)
	}
	if !strings.Contains(contents, "<OutputStreamName>${OriginStreamName}</OutputStreamName>") {
		t.Fatalf("expected rendered config to include <OutputStreamName>${OriginStreamName}</OutputStreamName>, got:\n%s", contents)
	}
	var parsed struct {
		IP   string `xml:"IP"`
		Bind struct {
			Address  string `xml:"Address"`
			IP       string `xml:"IP"`
			Managers struct {
				API struct {
					Port    string `xml:"Port"`
					TLSPort string `xml:"TLSPort"`
				} `xml:"API"`
			} `xml:"Managers"`
		} `xml:"Bind"`
	}

	if err := xml.Unmarshal(output, &parsed); err != nil {
		t.Fatalf("parse rendered output: %v", err)
	}

	if parsed.IP != "0.0.0.0" {
		t.Fatalf("expected root IP to be rendered, got %q", parsed.IP)
	}
	if parsed.Bind.IP != "" || parsed.Bind.Address != "" {
		t.Fatalf("expected root bind to omit host tags, got IP=%q Address=%q", parsed.Bind.IP, parsed.Bind.Address)
	}
	if parsed.Bind.Managers.API.Port != "8081" || parsed.Bind.Managers.API.TLSPort != "8082" {
		t.Fatalf("expected API ports to be rewritten, got %s/%s", parsed.Bind.Managers.API.Port, parsed.Bind.Managers.API.TLSPort)
	}
}

func TestOmeConfigRenderingPreservesXmlComments(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)

	envContents := strings.Join([]string{
		"BITRIVER_OME_BIND=0.0.0.0",
		"BITRIVER_OME_IP=0.0.0.0",
		"BITRIVER_OME_SERVER_PORT=8081",
		"BITRIVER_OME_SERVER_TLS_PORT=8082",
		"BITRIVER_OME_USERNAME=admin",
		"BITRIVER_OME_PASSWORD=password",
		"BITRIVER_OME_API_TOKEN=token",
		"BITRIVER_OME_TCP_RELAY=*:3478",
		"BITRIVER_OME_ICE_CANDIDATE=*:10000-10009/udp",
		"BITRIVER_OME_IMAGE_TAG=0.16.0",
	}, "\n")
	output := renderOMEConfig(t, repoRoot, envContents)

	comment := "<!-- Root <IP> is the canonical bind host; keep protocol sections inside <Bind>. -->"
	if !strings.Contains(string(output), comment) {
		t.Fatalf("expected comment to be preserved, got:\n%s", string(output))
	}
	var parsed struct{}
	if err := xml.Unmarshal(output, &parsed); err != nil {
		t.Fatalf("expected well-formed XML output, got error: %v", err)
	}
}

func TestOmeConfigRenderingUsesCanonicalAPIAccessToken(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Dir(wd)
	envContents := strings.Join([]string{
		"BITRIVER_OME_BIND=0.0.0.0",
		"BITRIVER_OME_IP=0.0.0.0",
		"BITRIVER_OME_SERVER_PORT=9000",
		"BITRIVER_OME_SERVER_TLS_PORT=9443",
		"BITRIVER_OME_API_TOKEN=token<&>'\"",
		"BITRIVER_OME_TCP_RELAY=*:3478",
		"BITRIVER_OME_ICE_CANDIDATE=*:10000-10009/udp",
		"BITRIVER_OME_IMAGE_TAG=0.16.0",
	}, "\n")
	rendered := renderOMEConfig(t, repoRoot, envContents)

	contents := string(rendered)
	if !strings.Contains(contents, "<Managers>") || !strings.Contains(contents, "<API>") {
		t.Fatalf("expected rendered config to include top-level <Managers><API> auth block, got:\n%s", contents)
	}
	if strings.Contains(contents, "<AccessTokens>") {
		t.Fatalf("expected canonical <AccessToken> without <AccessTokens> wrapper, got:\n%s", contents)
	}
	if strings.Contains(contents, "<Authentication>") {
		t.Fatalf("expected rendered config to omit unsupported API <Authentication> block, got:\n%s", contents)
	}
	var parsed struct {
		Managers struct {
			API struct {
				AccessToken string `xml:"AccessToken"`
				Port        string `xml:"Port"`
				TLSPort     string `xml:"TLSPort"`
				WorkerCount string `xml:"WorkerCount"`
			} `xml:"API"`
		} `xml:"Managers"`
		Bind struct {
			Managers struct {
				API struct {
					AccessToken string `xml:"AccessToken"`
					Port        string `xml:"Port"`
					TLSPort     string `xml:"TLSPort"`
					WorkerCount string `xml:"WorkerCount"`
				} `xml:"API"`
			} `xml:"Managers"`
		} `xml:"Bind"`
	}
	if err := xml.Unmarshal(rendered, &parsed); err != nil {
		t.Fatalf("expected rendered config to be parseable XML, got error: %v", err)
	}
	if parsed.Managers.API.AccessToken != "token<&>'\"" {
		t.Fatalf("expected top-level auth access token to unmarshal correctly, got %q", parsed.Managers.API.AccessToken)
	}
	if parsed.Managers.API.Port != "" || parsed.Managers.API.TLSPort != "" || parsed.Managers.API.WorkerCount != "" {
		t.Fatalf("expected top-level <Managers><API> auth block to omit listener-only fields, got port=%q tls=%q workers=%q", parsed.Managers.API.Port, parsed.Managers.API.TLSPort, parsed.Managers.API.WorkerCount)
	}
	if parsed.Bind.Managers.API.AccessToken != "" {
		t.Fatalf("expected <Bind><Managers><API> to omit auth-only <AccessToken>, got %q", parsed.Bind.Managers.API.AccessToken)
	}
	if parsed.Bind.Managers.API.Port != "8081" || parsed.Bind.Managers.API.TLSPort != "8082" || parsed.Bind.Managers.API.WorkerCount != "1" {
		t.Fatalf("expected <Bind><Managers><API> listener fields to follow BITRIVER_OME_HTTP_* defaults, got port=%q tls=%q workers=%q", parsed.Bind.Managers.API.Port, parsed.Bind.Managers.API.TLSPort, parsed.Bind.Managers.API.WorkerCount)
	}
}
func renderOMEConfig(t *testing.T, repoRoot, envContents string) []byte {
	t.Helper()

	envPath := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(envPath, []byte(envContents+"\n"), 0o644); err != nil {
		t.Fatalf("write env file: %v", err)
	}

	outputPath := filepath.Join(t.TempDir(), "Server.generated.xml")

	cmd := exec.Command("go", "run", "./cmd/bitriver", "ome", "render", "--force", "--env-file", envPath, "--output", outputPath)
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(),
		"GOTOOLCHAIN=local",
		"GOPROXY=off",
		"GOSUMDB=off",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go renderer failed: %v\n%s", err, output)
	}

	rendered, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read generated output: %v", err)
	}

	return rendered
}

func extractSection(output, startMarker, endMarker string) string {
	start := strings.Index(output, startMarker)
	end := strings.Index(output, endMarker)
	if start == -1 || end == -1 || end <= start {
		return ""
	}
	section := output[start+len(startMarker) : end]
	return strings.TrimSpace(section)
}

func extractTagValue(t *testing.T, output, tag string) string {
	t.Helper()

	re := regexp.MustCompile(fmt.Sprintf(`(?s)<%s>(.*?)</%s>`, tag, tag))
	matches := re.FindStringSubmatch(output)
	if len(matches) < 2 {
		t.Fatalf("missing <%s> tag in output:\n%s", tag, output)
	}
	return matches[1]
}
