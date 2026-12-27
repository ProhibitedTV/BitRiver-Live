package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"bitriver-live/internal/observability/metrics"
)

const testToken = "test-token"

func useStubFFmpeg(t *testing.T) string {
	t.Helper()
	shimDir := t.TempDir()
	shimPath := filepath.Join(shimDir, "ffmpeg")
	if runtime.GOOS == "windows" {
		shimPath = writeWindowsFFmpegStub(t, shimDir)
	} else {
		shimContents := "#!/usr/bin/env sh\nBITRIVER_FFMPEG_HELPER=1 exec \"$BITRIVER_FFMPEG_HELPER_EXE\" -test.run=TestFFmpegHelperProcess -- \"$@\"\n"
		if err := os.WriteFile(shimPath, []byte(shimContents), 0o755); err != nil {
			t.Fatalf("write ffmpeg shim: %v", err)
		}
	}
	t.Setenv("BITRIVER_FFMPEG_HELPER_EXE", os.Args[0])
	pathList := []string{shimDir}
	if existing := os.Getenv("PATH"); existing != "" {
		pathList = append(pathList, existing)
	}
	t.Setenv("PATH", strings.Join(pathList, string(os.PathListSeparator)))
	resolved, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatalf("ffmpeg stub not on PATH: %v", err)
	}
	if !sameExecutablePath(resolved, shimPath) {
		resolvedInfo, err := os.Stat(resolved)
		if err != nil {
			t.Fatalf("stat resolved ffmpeg shim: %v", err)
		}
		shimInfo, err := os.Stat(shimPath)
		if err != nil {
			t.Fatalf("stat expected ffmpeg shim: %v", err)
		}
		if !os.SameFile(resolvedInfo, shimInfo) {
			t.Fatalf("unexpected ffmpeg path: %s", resolved)
		}
	}
	return shimPath
}

func TestFFmpegHelperProcess(t *testing.T) {
	if os.Getenv("BITRIVER_FFMPEG_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, arg := range args {
		if arg == "--" {
			if err := runFFmpegStub(args[i+1:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	fmt.Fprintln(os.Stderr, "missing ffmpeg helper argument separator")
	os.Exit(1)
}

func runFFmpegStub(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("missing ffmpeg output target")
	}
	outputTarget := args[len(args)-1]
	masterName := "index.m3u8"
	segmentPattern := ""
	varStreamMap := ""
	format := ""

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-master_pl_name":
			if i+1 >= len(args) {
				return fmt.Errorf("missing -master_pl_name value")
			}
			masterName = args[i+1]
			i++
		case "-var_stream_map":
			if i+1 >= len(args) {
				return fmt.Errorf("missing -var_stream_map value")
			}
			varStreamMap = args[i+1]
			i++
		case "-hls_segment_filename":
			if i+1 >= len(args) {
				return fmt.Errorf("missing -hls_segment_filename value")
			}
			segmentPattern = args[i+1]
			i++
		case "-f":
			if i+1 >= len(args) {
				return fmt.Errorf("missing -f value")
			}
			format = args[i+1]
			i++
		}
	}

	if format != "hls" {
		target := filepath.FromSlash(outputTarget)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, nil, 0o644)
	}

	outputDirWithVariant := pathDirSlash(outputTarget)
	outputRoot := strings.TrimSuffix(outputDirWithVariant, "/%v")
	masterPath := joinSlash(outputRoot, masterName)
	if err := os.MkdirAll(filepath.FromSlash(outputRoot), 0o755); err != nil {
		return err
	}

	names, bandwidths := parseVariantStreamMap(varStreamMap)
	if len(names) == 0 {
		names = []string{"variant"}
	}

	var master bytes.Buffer
	master.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
	for idx, name := range names {
		bandwidth := bandwidths[idx]
		if bandwidth == "" {
			bandwidth = strconv.Itoa((idx + 1) * 1000000)
		}
		master.WriteString("#EXT-X-STREAM-INF:BANDWIDTH=" + bandwidth + "\n")
		master.WriteString(name + "/index.m3u8\n")
	}
	if err := writeStubFile(masterPath, master.Bytes()); err != nil {
		return err
	}

	delay := 200 * time.Millisecond
	if raw := strings.TrimSpace(os.Getenv("FFMPEG_STUB_DELAY")); raw != "" {
		if parsed, err := time.ParseDuration(raw); err == nil {
			delay = parsed
		} else if seconds, err := strconv.ParseFloat(raw, 64); err == nil {
			delay = time.Duration(seconds * float64(time.Second))
		}
	}

	for idx, name := range names {
		variantPlaylist := strings.ReplaceAll(outputTarget, "%v", name)
		segmentFile := strings.ReplaceAll(segmentPattern, "%v", name)
		segmentFile = strings.ReplaceAll(segmentFile, "%06d", "000000")
		segmentFile = strings.ReplaceAll(segmentFile, "%d", "000000")
		if err := writeStubFile(segmentFile, []byte("stub-segment-"+name+"\n")); err != nil {
			return err
		}
		segmentBase := filepath.Base(filepath.FromSlash(segmentFile))
		playlist := []byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXTINF:4.000,\n" + segmentBase + "\n#EXT-X-ENDLIST\n")
		if err := writeStubFile(variantPlaylist, playlist); err != nil {
			return err
		}
		if idx < len(names)-1 || delay > 0 {
			time.Sleep(delay)
		}
	}
	return nil
}

func pathDirSlash(value string) string {
	value = strings.TrimRight(filepath.ToSlash(value), "/")
	idx := strings.LastIndex(value, "/")
	if idx == -1 {
		return "."
	}
	return value[:idx]
}

func joinSlash(parts ...string) string {
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.Trim(part, "/")
		if trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	if len(parts) > 0 && strings.HasPrefix(parts[0], "/") {
		return "/" + strings.Join(cleaned, "/")
	}
	return strings.Join(cleaned, "/")
}

func parseVariantStreamMap(value string) ([]string, []string) {
	var names []string
	var bandwidths []string
	for idx, entry := range strings.Fields(value) {
		name := fmt.Sprintf("variant-%d", idx)
		bandwidth := ""
		for _, token := range strings.Split(entry, ",") {
			switch {
			case strings.HasPrefix(token, "name:"):
				name = strings.TrimPrefix(token, "name:")
			case strings.HasPrefix(token, "bandwidth:"):
				bandwidth = strings.TrimPrefix(token, "bandwidth:")
			}
		}
		names = append(names, name)
		bandwidths = append(bandwidths, bandwidth)
	}
	return names, bandwidths
}

func writeStubFile(name string, data []byte) error {
	target := filepath.FromSlash(name)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}

func supportsDirectorySymlink(t *testing.T) bool {
	t.Helper()
	root := t.TempDir()
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "link")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("prepare symlink target: %v", err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Logf("directory symlink support unavailable on this host: %v", err)
		return false
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Logf("directory symlink support unavailable on this host: %v", err)
		return false
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Logf("directory symlink probe did not create a symlink: %s", info.Mode())
		return false
	}
	return true
}

func componentStatus(payload healthResponse, name string) string {
	if payload.Components == nil {
		return ""
	}
	component := payload.Components[name]
	if component == nil {
		return ""
	}
	status, _ := component["status"].(string)
	return status
}

func runningProcessCount(s *server) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.processes)
}

func writeWindowsFFmpegStub(t *testing.T, stubDir string) string {
	t.Helper()
	if err := os.MkdirAll(stubDir, 0o755); err != nil {
		t.Fatalf("create ffmpeg stub temp dir: %v", err)
	}
	stubSourcePath := filepath.Join(stubDir, "main.go")
	stubBinaryPath := filepath.Join(stubDir, "ffmpeg.exe")
	shimSource := `package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type variant struct {
	name      string
	bandwidth string
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("expected ffmpeg arguments")
	}

	outputTarget := args[len(args)-1]
	masterName := "index.m3u8"
	segmentPattern := ""
	varStreamMap := ""
	format := ""

	for i := 0; i < len(args); {
		switch args[i] {
		case "-master_pl_name":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for %s", args[i])
			}
			masterName = args[i+1]
			i += 2
		case "-var_stream_map":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for %s", args[i])
			}
			varStreamMap = args[i+1]
			i += 2
		case "-hls_segment_filename":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for %s", args[i])
			}
			segmentPattern = args[i+1]
			i += 2
		case "-f":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for %s", args[i])
			}
			format = args[i+1]
			i += 2
		default:
			i++
		}
	}

	if format != "hls" {
		if err := os.MkdirAll(filepath.Dir(outputTarget), 0o755); err != nil {
			return fmt.Errorf("prepare non-hls output: %w", err)
		}
		if err := os.WriteFile(outputTarget, []byte{}, 0o644); err != nil {
			return fmt.Errorf("write non-hls output: %w", err)
		}
		return nil
	}

	outputDirWithVariant := filepath.Dir(outputTarget)
	outputRoot := strings.TrimSuffix(strings.TrimSuffix(outputDirWithVariant, "/%v"), "\\%v")
	if err := os.MkdirAll(outputRoot, 0o755); err != nil {
		return fmt.Errorf("prepare output root: %w", err)
	}

	variants := []variant{}
	for idx, entry := range strings.Fields(varStreamMap) {
		current := variant{name: fmt.Sprintf("variant-%d", idx)}
		for _, token := range strings.Split(entry, ",") {
			switch {
			case strings.HasPrefix(token, "name:"):
				current.name = strings.TrimPrefix(token, "name:")
			case strings.HasPrefix(token, "bandwidth:"):
				current.bandwidth = strings.TrimPrefix(token, "bandwidth:")
			}
		}
		variants = append(variants, current)
	}
	if len(variants) == 0 {
		variants = append(variants, variant{name: "variant"})
	}

	var master strings.Builder
	master.WriteString("#EXTM3U\n")
	master.WriteString("#EXT-X-VERSION:3\n")
	for idx, currentVariant := range variants {
		bandwidth := currentVariant.bandwidth
		if bandwidth == "" {
			bandwidth = strconv.Itoa((idx + 1) * 1000000)
		}
		fmt.Fprintf(&master, "#EXT-X-STREAM-INF:BANDWIDTH=%s\n", bandwidth)
		fmt.Fprintf(&master, "%s/index.m3u8\n", currentVariant.name)
	}
	masterPath := filepath.Join(outputRoot, masterName)
	if err := os.WriteFile(masterPath, []byte(master.String()), 0o644); err != nil {
		return fmt.Errorf("write master playlist: %w", err)
	}

	delay := 200 * time.Millisecond
	if raw := strings.TrimSpace(os.Getenv("FFMPEG_STUB_DELAY")); raw != "" {
		seconds, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return fmt.Errorf("parse FFMPEG_STUB_DELAY: %w", err)
		}
		delay = time.Duration(seconds * float64(time.Second))
	}

	for _, currentVariant := range variants {
		variantPlaylist := strings.ReplaceAll(outputTarget, "%v", currentVariant.name)
		segmentFile := strings.ReplaceAll(segmentPattern, "%v", currentVariant.name)
		segmentFile = strings.ReplaceAll(segmentFile, "%06d", "000000")
		segmentFile = strings.ReplaceAll(segmentFile, "%d", "000000")

		if err := os.MkdirAll(filepath.Dir(variantPlaylist), 0o755); err != nil {
			return fmt.Errorf("prepare variant playlist dir: %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(segmentFile), 0o755); err != nil {
			return fmt.Errorf("prepare segment dir: %w", err)
		}
		if err := os.WriteFile(segmentFile, []byte("stub-segment-"+currentVariant.name+"\n"), 0o644); err != nil {
			return fmt.Errorf("write segment: %w", err)
		}

		variantData := strings.Join([]string{
			"#EXTM3U",
			"#EXT-X-VERSION:3",
			"#EXTINF:4.000,",
			filepath.Base(segmentFile),
			"#EXT-X-ENDLIST",
			"",
		}, "\n")
		if err := os.WriteFile(variantPlaylist, []byte(variantData), 0o644); err != nil {
			return fmt.Errorf("write variant playlist: %w", err)
		}
		time.Sleep(delay)
	}

	return nil
}
`
	if err := os.WriteFile(stubSourcePath, []byte(shimSource), 0o644); err != nil {
		t.Fatalf("write ffmpeg shim source: %v", err)
	}
	cmd := exec.Command("go", "build", "-o", stubBinaryPath, stubSourcePath)
	cmd.Env = append(os.Environ(),
		"GOTOOLCHAIN=local",
		"GOPROXY=off",
		"GOSUMDB=off",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build ffmpeg shim: %v\n%s", err, output)
	}
	return stubBinaryPath
}

func sameExecutablePath(got string, want string) bool {
	got = filepath.Clean(got)
	want = filepath.Clean(want)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(got, want)
	}
	return got == want
}

func writeStubSample(t *testing.T, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatalf("prepare sample directory: %v", err)
	}
	if err := os.WriteFile(dst, []byte("stub-sample"), 0o644); err != nil {
		t.Fatalf("write stub sample: %v", err)
	}
}

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestRegistry() *metrics.Registry {
	registry := metrics.NewRegistry()
	registry.Recorder.Reset()
	return registry
}

func newBufferLogger() (*slog.Logger, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})), buf
}

type healthResponse struct {
	Status     string                    `json:"status"`
	Components map[string]map[string]any `json:"components"`
	Running    int                       `json:"runningJobs"`
}

type controlledTranscoderLauncher struct {
	started    chan *controlledTranscoderProcess
	beforeExit func(*transcodePlan) error
}

type controlledTranscoderProcess struct {
	id         string
	plan       *transcodePlan
	done       chan struct{}
	onExit     func(error)
	beforeExit func(*transcodePlan) error
	once       sync.Once
}

func newControlledTranscoderLauncher(beforeExit func(*transcodePlan) error) *controlledTranscoderLauncher {
	return &controlledTranscoderLauncher{
		started:    make(chan *controlledTranscoderProcess, 8),
		beforeExit: beforeExit,
	}
}

func (l *controlledTranscoderLauncher) install(srv *server) {
	srv.launchProcess = func(id string, plan *transcodePlan, onExit func(error)) (*processState, error) {
		proc := &controlledTranscoderProcess{
			id:         id,
			plan:       plan,
			done:       make(chan struct{}),
			onExit:     onExit,
			beforeExit: l.beforeExit,
		}
		l.started <- proc
		return &processState{cancel: proc.cancel, done: proc.done}, nil
	}
}

func (l *controlledTranscoderLauncher) next(t *testing.T, reason string) *controlledTranscoderProcess {
	t.Helper()
	select {
	case proc := <-l.started:
		return proc
	case <-time.After(5 * time.Second):
		t.Fatalf("expected controlled transcoder process to start: %s", reason)
		return nil
	}
}

func (p *controlledTranscoderProcess) complete(t *testing.T, exitErr error) {
	t.Helper()
	var beforeExitErr error
	p.once.Do(func() {
		if exitErr == nil && p.beforeExit != nil {
			beforeExitErr = p.beforeExit(p.plan)
			exitErr = beforeExitErr
		}
		if p.onExit != nil {
			p.onExit(exitErr)
		}
		close(p.done)
	})
	if beforeExitErr != nil {
		t.Fatalf("complete controlled transcode %s: %v", p.id, beforeExitErr)
	}
}

func (p *controlledTranscoderProcess) cancel() {
	p.once.Do(func() {
		close(p.done)
	})
}

func startStubTranscoder(t *testing.T, tempDir string) (*server, *httptest.Server, *controlledTranscoderLauncher) {
	t.Helper()
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_BASE_URL", "https://cdn.example.com/hls")
	srv, err := newServer(testToken, tempDir, newTestLogger(), newTestRegistry())
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	launcher := newControlledTranscoderLauncher(nil)
	launcher.install(srv)
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	return srv, ts, launcher
}

func TestAuthorizeValidToken(t *testing.T) {
	logger, buf := newBufferLogger()
	s := &server{token: testToken, logger: logger}
	req := httptest.NewRequest(http.MethodPost, "/v1/jobs", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)

	if !s.authorize(req) {
		t.Fatalf("expected token %q to be authorized", testToken)
	}
	if out := buf.String(); out != "" {
		t.Fatalf("expected no warnings for valid token, got: %s", out)
	}
}

func TestAuthorizeInvalidTokenLogsWarning(t *testing.T) {
	logger, buf := newBufferLogger()
	s := &server{token: testToken, logger: logger}
	req := httptest.NewRequest(http.MethodPost, "/v1/jobs", nil)
	req.RemoteAddr = "192.0.2.10:1234"
	req.Header.Set("Authorization", "Bearer invalid")

	if s.authorize(req) {
		t.Fatalf("expected invalid token to be rejected")
	}
	log := buf.String()
	if !strings.Contains(log, "authorization failed") {
		t.Fatalf("expected authorization failure to be logged, got: %s", log)
	}
	if !strings.Contains(log, "invalid_token") {
		t.Fatalf("expected reason to mention invalid token, got: %s", log)
	}
}

func TestProcessLoggerUsesUploadContext(t *testing.T) {
	var logs bytes.Buffer
	srv := &server{
		logger: slog.New(slog.NewTextHandler(&logs, nil)),
		jobs:   make(map[string]*job),
		uploads: map[string]*uploadJob{
			"upload-job": {
				ID:        "upload-job",
				UploadID:  "upload-record",
				ChannelID: "channel-1",
				SourceURL: "https://media.example/source.mp4?token=secret",
			},
		},
	}

	srv.processLogger("upload-job").Error("ffmpeg exited", "error", "exit status 1")

	output := logs.String()
	for _, expected := range []string{
		"job_id=upload-job",
		"upload_id=upload-record",
		"channel_id=channel-1",
		"msg=\"ffmpeg exited\"",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("upload process log missing %q: %s", expected, output)
		}
	}
	if strings.Contains(output, "token=secret") {
		t.Fatalf("upload process log exposed the signed source URL: %s", output)
	}
}

func TestBuildTranscodePlanUsesSupportedHLSVariantMap(t *testing.T) {
	plan, err := buildTranscodePlan("rtmp://srs:1935/live/key", filepath.Join(t.TempDir(), "live"), []rendition{
		{Name: "1080p", Bitrate: 6000},
		{Name: "720p", Bitrate: 4000},
	})
	if err != nil {
		t.Fatalf("buildTranscodePlan: %v", err)
	}

	var variantMap string
	for idx, arg := range plan.args {
		if arg == "-var_stream_map" && idx+1 < len(plan.args) {
			variantMap = plan.args[idx+1]
			break
		}
	}
	want := "v:0,a:0,name:1080p v:1,a:1,name:720p"
	if variantMap != want {
		t.Fatalf("unexpected HLS variant map: got %q want %q", variantMap, want)
	}
	if strings.Contains(variantMap, "bandwidth:") || strings.Contains(variantMap, "resolution:") {
		t.Fatalf("variant map contains unsupported HLS keys: %q", variantMap)
	}
}

func TestWindowsCommandInterpreterPrefersComSpec(t *testing.T) {
	want := filepath.Join(t.TempDir(), "custom-cmd.exe")
	t.Setenv("COMSPEC", want)
	t.Setenv("SystemRoot", filepath.Join(t.TempDir(), "windows"))

	if got := windowsCommandInterpreter(); got != want {
		t.Fatalf("unexpected Windows command interpreter: got %q want %q", got, want)
	}
}

func TestJobProducesSegmentsAndCanBeStopped(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping transcoder lifecycle in short mode")
	}
	t.Setenv("FFMPEG_STUB_DELAY", "1")
	useStubFFmpeg(t)
	canAssertLiveMirror := supportsDirectorySymlink(t)

	tempDir := t.TempDir()
	sample := filepath.Join(tempDir, "sample.mp4")
	writeStubSample(t, sample)

	publicDir := filepath.Join(tempDir, "public")
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_BASE_URL", "https://cdn.example.com/hls")
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_DIR", publicDir)

	srv, err := newServer(testToken, tempDir, newTestLogger(), newTestRegistry())
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	publicSrv := httptest.NewServer(http.FileServer(http.Dir(publicDir)))
	defer publicSrv.Close()

	client := ts.Client()
	authHeader := "Bearer " + testToken

	renditions := []map[string]any{
		{"name": "720p", "bitrate": 2800},
		{"name": "480p", "bitrate": 1500},
	}
	body, err := json.Marshal(map[string]any{
		"channelId":  "channel-1",
		"sessionId":  "session-1",
		"originUrl":  sample,
		"renditions": renditions,
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/jobs", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build job request: %v", err)
	}
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("post job: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusCreated {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("unexpected status: %d (%s)", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var jobResp jobResponse
	if err := json.NewDecoder(resp.Body).Decode(&jobResp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(jobResp.JobIDs) == 0 {
		t.Fatalf("expected job id")
	}
	if jobResp.JobID == "" {
		t.Fatalf("expected jobId field to be populated")
	}
	jobID := jobResp.JobIDs[0]
	if jobResp.JobID != jobID {
		t.Fatalf("expected jobId %s, got %s", jobID, jobResp.JobID)
	}
	if len(jobResp.Renditions) == 0 {
		t.Fatalf("expected renditions in response")
	}
	var jobRenditions []rendition
	if err := json.Unmarshal(jobResp.Renditions, &jobRenditions); err != nil {
		t.Fatalf("decode job renditions: %v", err)
	}
	if len(jobRenditions) == 0 {
		t.Fatalf("expected at least one rendition in job response")
	}
	livePrefix := fmt.Sprintf("https://cdn.example.com/hls/live/%s/", jobID)
	if !strings.HasPrefix(jobRenditions[0].ManifestURL, livePrefix) {
		t.Fatalf("unexpected live rendition manifest: %s", jobRenditions[0].ManifestURL)
	}
	master := filepath.Join(tempDir, "live", jobID, "index.m3u8")
	liveLink := filepath.Join(publicDir, "live", jobID)

	if canAssertLiveMirror {
		waitFor(t, 30*time.Second, "expected live manifest to be served", func() bool {
			resp, err := http.Get(publicSrv.URL + fmt.Sprintf("/live/%s/index.m3u8", jobID))
			if err != nil {
				return false
			}
			defer func() {
				_ = resp.Body.Close()
			}()
			if resp.StatusCode != http.StatusOK {
				return false
			}
			data, err := io.ReadAll(resp.Body)
			if err != nil {
				return false
			}
			return len(data) > 0
		})

		info, err := os.Lstat(liveLink)
		if err != nil {
			t.Fatalf("stat live symlink: %v", err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected live mirror to be a symlink, got %s", info.Mode())
		}
		target, err := os.Readlink(liveLink)
		if err != nil {
			t.Fatalf("read live symlink: %v", err)
		}
		expectedTarget, err := filepath.Abs(filepath.Join(tempDir, "live", jobID))
		if err != nil {
			t.Fatalf("resolve expected target: %v", err)
		}
		resolvedTarget, err := filepath.Abs(target)
		if err != nil {
			t.Fatalf("resolve live symlink target: %v", err)
		}
		if resolvedTarget != expectedTarget {
			t.Fatalf("unexpected live symlink target: %s", resolvedTarget)
		}
	} else {
		t.Log("skipping live mirror symlink assertions because this host cannot create directory symlinks")
	}

	waitFor(t, 30*time.Second, "expected master playlist file to exist", func() bool {
		_, err := os.Stat(master)
		return err == nil
	})
	waitFor(t, 30*time.Second, "expected first job process to stop", func() bool {
		srv.mu.RLock()
		_, running := srv.processes[jobID]
		srv.mu.RUnlock()
		return !running
	})

	if canAssertLiveMirror {
		waitFor(t, 5*time.Second, "expected live symlink to be removed", func() bool {
			_, err := os.Lstat(liveLink)
			return errors.Is(err, os.ErrNotExist)
		})
	}

	metaPath := filepath.Join(tempDir, "live", jobID, "metadata.json")
	persisted := waitForStoppedJobMetadata(t, metaPath, "expected stopped metadata for first job")
	if persisted.Playback != filepath.ToSlash(master) {
		t.Fatalf("unexpected playback path: %s", persisted.Playback)
	}
	variants, err := filepath.Glob(filepath.Join(tempDir, "live", jobID, "*", "index.m3u8"))
	if err != nil {
		t.Fatalf("glob variants: %v", err)
	}
	if len(variants) == 0 {
		t.Fatalf("expected variant playlists")
	}

	masterData, err := os.ReadFile(master)
	if err != nil {
		t.Fatalf("read master playlist: %v", err)
	}
	scanner := bufio.NewScanner(bytes.NewReader(masterData))
	bandwidths := make(map[int]struct{})
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			continue
		}
		attrs := strings.Split(strings.TrimPrefix(line, "#EXT-X-STREAM-INF:"), ",")
		for _, attr := range attrs {
			trimmed := strings.TrimSpace(attr)
			if !strings.HasPrefix(trimmed, "BANDWIDTH=") {
				continue
			}
			value := strings.TrimPrefix(trimmed, "BANDWIDTH=")
			parsed, err := strconv.Atoi(value)
			if err != nil {
				t.Fatalf("parse bandwidth %q: %v", value, err)
			}
			bandwidths[parsed] = struct{}{}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan master playlist: %v", err)
	}
	if len(bandwidths) != len(renditions) {
		t.Fatalf("expected %d unique bandwidth entries, got %d", len(renditions), len(bandwidths))
	}
	for bw := range bandwidths {
		if bw <= 0 {
			t.Fatalf("expected positive bandwidth, got %d", bw)
		}
	}

	if len(persisted.Renditions) != len(renditions) {
		t.Fatalf("expected %d renditions in metadata, got %d", len(renditions), len(persisted.Renditions))
	}
	seenBitrates := make(map[int]struct{})
	for _, variant := range persisted.Renditions {
		if variant.ManifestURL == "" {
			t.Fatalf("expected manifest url for rendition %s", variant.Name)
		}
		if variant.Bitrate <= 0 {
			t.Fatalf("expected positive total bitrate for rendition %s", variant.Name)
		}
		if variant.VideoBitrate <= 0 {
			t.Fatalf("expected video bitrate for rendition %s", variant.Name)
		}
		if variant.AudioBitrate <= 0 {
			t.Fatalf("expected audio bitrate for rendition %s", variant.Name)
		}
		if variant.Width <= 0 || variant.Height <= 0 {
			t.Fatalf("expected resolution for rendition %s", variant.Name)
		}
		if variant.VideoProfile == "" {
			t.Fatalf("expected video profile for rendition %s", variant.Name)
		}
		if _, exists := seenBitrates[variant.Bitrate]; exists {
			t.Fatalf("expected unique bitrate per rendition, found duplicate %d", variant.Bitrate)
		}
		seenBitrates[variant.Bitrate] = struct{}{}
	}

	// start a second job and cancel it via DELETE
	body2, err := json.Marshal(map[string]any{
		"channelId":  "channel-2",
		"sessionId":  "session-2",
		"originUrl":  sample,
		"renditions": []map[string]any{{"name": "360p", "bitrate": 800}},
	})
	if err != nil {
		t.Fatalf("marshal request 2: %v", err)
	}
	req2, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/jobs", bytes.NewReader(body2))
	if err != nil {
		t.Fatalf("build job request 2: %v", err)
	}
	req2.Header.Set("Authorization", authHeader)
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("post job 2: %v", err)
	}
	if resp2.StatusCode != http.StatusCreated {
		t.Fatalf("unexpected status 2: %d", resp2.StatusCode)
	}
	var jobResp2 jobResponse
	if err := json.NewDecoder(resp2.Body).Decode(&jobResp2); err != nil {
		t.Fatalf("decode response 2: %v", err)
	}
	_ = resp2.Body.Close()
	if len(jobResp2.JobIDs) == 0 {
		t.Fatalf("expected second job id")
	}
	jobID2 := jobResp2.JobIDs[0]
	liveLink2 := filepath.Join(publicDir, "live", jobID2)

	reqDel, err := http.NewRequest(http.MethodDelete, ts.URL+"/v1/jobs/"+jobID2, nil)
	if err != nil {
		t.Fatalf("build delete: %v", err)
	}
	reqDel.Header.Set("Authorization", authHeader)
	respDel, err := client.Do(reqDel)
	if err != nil {
		t.Fatalf("delete job: %v", err)
	}
	_ = respDel.Body.Close()
	if respDel.StatusCode != http.StatusNoContent {
		t.Fatalf("unexpected delete status: %d", respDel.StatusCode)
	}

	waitFor(t, 30*time.Second, "expected cancelled job process to stop", func() bool {
		srv.mu.RLock()
		_, running := srv.processes[jobID2]
		srv.mu.RUnlock()
		return !running
	})

	if canAssertLiveMirror {
		waitFor(t, 5*time.Second, "expected cancelled job symlink cleanup", func() bool {
			_, err := os.Lstat(liveLink2)
			return errors.Is(err, os.ErrNotExist)
		})
	}

	metaPath2 := filepath.Join(tempDir, "live", jobID2, "metadata.json")
	waitForStoppedJobMetadata(t, metaPath2, "expected stopped metadata for cancelled job")
	health, status := fetchHealth(t, ts)
	if status != http.StatusOK || health.Status != "ok" {
		t.Fatalf("intentional job stop must not leave transcoder unhealthy: status=%d payload=%+v", status, health)
	}
}

func TestNewServerRequiresPublicBaseURL(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_BASE_URL", "")
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_DIR", "")

	if _, err := newServer(testToken, tempDir, newTestLogger(), newTestRegistry()); err == nil {
		t.Fatal("expected error when public base URL is unset")
	} else if !strings.Contains(err.Error(), "BITRIVER_TRANSCODER_PUBLIC_BASE_URL must be configured") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUploadPublishesHTTPPlayback(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping upload flow in short mode")
	}
	t.Setenv("FFMPEG_STUB_DELAY", "0")

	tempDir := t.TempDir()
	workDir := filepath.Join(tempDir, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("mkdir work: %v", err)
	}
	sample := "https://media.example/sample.mp4"

	publicDir := filepath.Join(tempDir, "public")
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_BASE_URL", "https://cdn.example.com/hls")
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_DIR", publicDir)

	srv, err := newServer(testToken, workDir, newTestLogger(), newTestRegistry())
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	launcher := newControlledTranscoderLauncher(func(plan *transcodePlan) error {
		return runFFmpegStub(plan.args)
	})
	launcher.install(srv)
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()

	client := ts.Client()

	renditions := []map[string]any{
		{"name": "720p", "bitrate": 2800},
	}
	body, err := json.Marshal(map[string]any{
		"channelId":  "channel-1",
		"uploadId":   "upload-1",
		"sourceUrl":  sample,
		"filename":   "sample.mp4",
		"renditions": renditions,
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	authHeader := "Bearer " + testToken
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/uploads", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build upload request: %v", err)
	}
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("post upload: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("unexpected status: %d", resp.StatusCode)
	}
	var uploadResp uploadResponse
	if err := json.NewDecoder(resp.Body).Decode(&uploadResp); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	if uploadResp.JobID == "" {
		t.Fatal("expected job id in upload response")
	}
	readStatus := func() uploadStatusResponse {
		t.Helper()
		statusReq, err := http.NewRequest(http.MethodGet, ts.URL+"/v1/uploads/"+uploadResp.JobID, nil)
		if err != nil {
			t.Fatalf("build upload status request: %v", err)
		}
		statusReq.Header.Set("Authorization", authHeader)
		statusResp, err := client.Do(statusReq)
		if err != nil {
			t.Fatalf("get upload status: %v", err)
		}
		defer statusResp.Body.Close()
		if statusResp.StatusCode != http.StatusOK {
			t.Fatalf("unexpected upload status response: %d", statusResp.StatusCode)
		}
		var payload uploadStatusResponse
		if err := json.NewDecoder(statusResp.Body).Decode(&payload); err != nil {
			t.Fatalf("decode upload status: %v", err)
		}
		return payload
	}
	if status := readStatus(); status.Status != "running" {
		t.Fatalf("expected running upload status before FFmpeg completion, got %+v", status)
	}
	expectedPlayback := fmt.Sprintf("https://cdn.example.com/hls/uploads/%s/index.m3u8", uploadResp.JobID)
	if uploadResp.PlaybackURL != expectedPlayback {
		t.Fatalf("unexpected playback url: %s", uploadResp.PlaybackURL)
	}
	if len(uploadResp.Renditions) == 0 {
		t.Fatal("expected rendition metadata in response")
	}
	var responseRenditions []rendition
	if err := json.Unmarshal(uploadResp.Renditions, &responseRenditions); err != nil {
		t.Fatalf("decode rendition response: %v", err)
	}
	if len(responseRenditions) == 0 {
		t.Fatal("expected at least one rendition in response payload")
	}
	prefix := fmt.Sprintf("https://cdn.example.com/hls/uploads/%s/", uploadResp.JobID)
	if !strings.HasPrefix(responseRenditions[0].ManifestURL, prefix) {
		t.Fatalf("unexpected rendition manifest url: %s", responseRenditions[0].ManifestURL)
	}

	launcher.next(t, "upload publish job").complete(t, nil)

	metadataPath := filepath.Join(workDir, "uploads", uploadResp.JobID, "metadata.json")
	var persisted uploadJob
	waitFor(t, 5*time.Second, "expected completed upload metadata", func() bool {
		data, err := os.ReadFile(metadataPath)
		if err != nil {
			return false
		}
		var candidate uploadJob
		if err := json.Unmarshal(data, &candidate); err != nil {
			return false
		}
		if candidate.CompletedAt == nil {
			return false
		}
		persisted = candidate
		return true
	})
	waitFor(t, 5*time.Second, "expected upload process to stop", func() bool {
		srv.mu.RLock()
		proc := srv.processes[uploadResp.JobID]
		srv.mu.RUnlock()
		return proc == nil
	})
	if persisted.Playback != expectedPlayback {
		t.Fatalf("unexpected persisted playback url: %s", persisted.Playback)
	}
	if status := readStatus(); status.Status != "completed" || status.Error != "" {
		t.Fatalf("expected completed upload status, got %+v", status)
	}
	for _, rendition := range persisted.Renditions {
		if !strings.HasPrefix(rendition.ManifestURL, prefix) {
			t.Fatalf("unexpected rendition url: %s", rendition.ManifestURL)
		}
	}
	publishedMaster := filepath.Join(publicDir, "uploads", uploadResp.JobID, "index.m3u8")
	if _, err := os.Stat(publishedMaster); err != nil {
		t.Fatalf("expected published master playlist: %v", err)
	}
}

func TestHandleJobsRecordsMetrics(t *testing.T) {
	metrics.Default().Reset()
	t.Cleanup(metrics.Default().Reset)

	tempDir := t.TempDir()
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_BASE_URL", "https://cdn.example.com/hls")
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_DIR", filepath.Join(tempDir, "public"))

	srv, err := newServer(testToken, tempDir, newTestLogger(), newTestRegistry())
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	srv.launchProcess = func(jobID string, plan *transcodePlan, onExit func(error)) (*processState, error) {
		return &processState{cancel: func() {}, done: make(chan struct{})}, nil
	}

	body, err := json.Marshal(map[string]any{
		"channelId":  "channel-1",
		"sessionId":  "session-1",
		"originUrl":  "https://cdn/source.m3u8",
		"renditions": []map[string]any{{"name": "720p", "bitrate": 2000}},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/jobs", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	res := httptest.NewRecorder()

	srv.handleJobs(res, req)

	if res.Code != http.StatusCreated {
		t.Fatalf("unexpected status: %d", res.Code)
	}

	events, active := metrics.Default().TranscoderJobCounts()
	if events[metrics.TranscoderJobLabel{Kind: "live", Status: "start"}] != 1 {
		t.Fatalf("expected one live start, got %d", events[metrics.TranscoderJobLabel{Kind: "live", Status: "start"}])
	}
	if events[metrics.TranscoderJobLabel{Kind: "live", Status: "fail"}] != 0 {
		t.Fatalf("expected zero live failures, got %d", events[metrics.TranscoderJobLabel{Kind: "live", Status: "fail"}])
	}
	if active != 1 {
		t.Fatalf("expected active jobs gauge of 1, got %d", active)
	}
}

func TestHandleJobsMetricsOnFailure(t *testing.T) {
	metrics.Default().Reset()
	t.Cleanup(metrics.Default().Reset)

	tempDir := t.TempDir()
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_BASE_URL", "https://cdn.example.com/hls")
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_DIR", filepath.Join(tempDir, "public"))

	srv, err := newServer(testToken, tempDir, newTestLogger(), newTestRegistry())
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	srv.launchProcess = func(jobID string, plan *transcodePlan, onExit func(error)) (*processState, error) {
		return nil, errors.New("ffmpeg missing")
	}

	body, err := json.Marshal(map[string]any{
		"channelId":  "channel-1",
		"sessionId":  "session-1",
		"originUrl":  "https://cdn/source.m3u8",
		"renditions": []map[string]any{{"name": "720p", "bitrate": 2000}},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/jobs", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	res := httptest.NewRecorder()

	srv.handleJobs(res, req)

	if res.Code != http.StatusInternalServerError {
		t.Fatalf("unexpected status: %d", res.Code)
	}

	events, active := metrics.Default().TranscoderJobCounts()
	if events[metrics.TranscoderJobLabel{Kind: "live", Status: "fail"}] != 1 {
		t.Fatalf("expected one live failure, got %d", events[metrics.TranscoderJobLabel{Kind: "live", Status: "fail"}])
	}
	if active != 0 {
		t.Fatalf("expected active jobs gauge of 0, got %d", active)
	}
}

func TestHandleUploadsRecordsMetrics(t *testing.T) {
	metrics.Default().Reset()
	t.Cleanup(metrics.Default().Reset)

	tempDir := t.TempDir()
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_BASE_URL", "https://cdn.example.com/hls")
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_DIR", filepath.Join(tempDir, "public"))

	srv, err := newServer(testToken, tempDir, newTestLogger(), newTestRegistry())
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	srv.launchProcess = func(jobID string, plan *transcodePlan, onExit func(error)) (*processState, error) {
		return &processState{cancel: func() {}, done: make(chan struct{})}, nil
	}

	body, err := json.Marshal(map[string]any{
		"channelId":  "channel-1",
		"uploadId":   "upload-1",
		"sourceUrl":  "https://cdn.example/source.mp4",
		"filename":   "source.mp4",
		"renditions": []map[string]any{{"name": "720p", "bitrate": 2000}},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/uploads", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	res := httptest.NewRecorder()

	srv.handleUploads(res, req)

	if res.Code != http.StatusAccepted {
		t.Fatalf("unexpected status: %d", res.Code)
	}

	events, active := metrics.Default().TranscoderJobCounts()
	if events[metrics.TranscoderJobLabel{Kind: "upload", Status: "start"}] != 1 {
		t.Fatalf("expected one upload start, got %d", events[metrics.TranscoderJobLabel{Kind: "upload", Status: "start"}])
	}
	if events[metrics.TranscoderJobLabel{Kind: "upload", Status: "fail"}] != 0 {
		t.Fatalf("expected zero upload failures, got %d", events[metrics.TranscoderJobLabel{Kind: "upload", Status: "fail"}])
	}
	if active != 1 {
		t.Fatalf("expected active jobs gauge of 1, got %d", active)
	}
}

func TestHandleUploadsMetricsOnFailure(t *testing.T) {
	metrics.Default().Reset()
	t.Cleanup(metrics.Default().Reset)

	tempDir := t.TempDir()
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_BASE_URL", "https://cdn.example.com/hls")
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_DIR", filepath.Join(tempDir, "public"))

	srv, err := newServer(testToken, tempDir, newTestLogger(), newTestRegistry())
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	srv.launchProcess = func(jobID string, plan *transcodePlan, onExit func(error)) (*processState, error) {
		return nil, errors.New("ffmpeg missing")
	}

	body, err := json.Marshal(map[string]any{
		"channelId":  "channel-1",
		"uploadId":   "upload-1",
		"sourceUrl":  "https://cdn.example/source.mp4",
		"filename":   "source.mp4",
		"renditions": []map[string]any{{"name": "720p", "bitrate": 2000}},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/uploads", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	res := httptest.NewRecorder()

	srv.handleUploads(res, req)

	if res.Code != http.StatusInternalServerError {
		t.Fatalf("unexpected status: %d", res.Code)
	}

	events, active := metrics.Default().TranscoderJobCounts()
	if events[metrics.TranscoderJobLabel{Kind: "upload", Status: "fail"}] != 1 {
		t.Fatalf("expected one upload failure, got %d", events[metrics.TranscoderJobLabel{Kind: "upload", Status: "fail"}])
	}
	if active != 0 {
		t.Fatalf("expected active jobs gauge of 0, got %d", active)
	}
}

func TestExitHandlersRecordMetrics(t *testing.T) {
	metrics.Default().Reset()
	t.Cleanup(metrics.Default().Reset)

	tempDir := t.TempDir()
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_BASE_URL", "https://cdn.example.com/hls")
	t.Setenv("BITRIVER_TRANSCODER_PUBLIC_DIR", filepath.Join(tempDir, "public"))

	srv, err := newServer(testToken, tempDir, newTestLogger(), newTestRegistry())
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	liveID := "job-exit"
	uploadID := "upload-exit"
	srv.jobs[liveID] = &job{ID: liveID}
	srv.uploads[uploadID] = &uploadJob{ID: uploadID}

	metrics.TranscoderJobStarted("live")
	metrics.TranscoderJobStarted("upload")

	srv.makeJobExitHandler(liveID)(nil)
	srv.makeUploadExitHandler(uploadID)(errors.New("ffmpeg error"))

	events, active := metrics.Default().TranscoderJobCounts()
	if events[metrics.TranscoderJobLabel{Kind: "live", Status: "complete"}] != 1 {
		t.Fatalf("expected one live completion, got %d", events[metrics.TranscoderJobLabel{Kind: "live", Status: "complete"}])
	}
	if events[metrics.TranscoderJobLabel{Kind: "upload", Status: "fail"}] != 1 {
		t.Fatalf("expected one upload failure, got %d", events[metrics.TranscoderJobLabel{Kind: "upload", Status: "fail"}])
	}
	if active != 0 {
		t.Fatalf("expected active jobs gauge of 0, got %d", active)
	}
}

func waitFor(t *testing.T, timeout time.Duration, reason string, fn func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		if fn() {
			return
		}

		select {
		case <-ctx.Done():
			t.Fatalf("condition not met within %s (%s): %v", timeout, reason, ctx.Err())
		case <-ticker.C:
		}
	}
}

func waitForStoppedJobMetadata(t *testing.T, path, reason string) job {
	t.Helper()
	var persisted job
	waitFor(t, 5*time.Second, reason, func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		var candidate job
		if err := json.Unmarshal(data, &candidate); err != nil {
			return false
		}
		if candidate.StoppedAt == nil {
			return false
		}
		persisted = candidate
		return true
	})
	return persisted
}

func TestHealthTracksFFmpegFailuresAndRecovery(t *testing.T) {
	tempDir := t.TempDir()
	initialErr := errors.New("ffmpeg crashed")
	srv, ts, launcher := startStubTranscoder(t, tempDir)
	srv.publicBase = ""

	submitJob(t, ts, "file:///tmp/input.mp4")
	launcher.next(t, "failed live health job").complete(t, initialErr)

	waitFor(t, 2*time.Second, "expected degraded health status after ffmpeg failure", func() bool {
		status, _ := fetchHealth(t, ts)
		return status.Status == "degraded" && componentStatus(status, componentFFmpeg) == "error"
	})

	submitJob(t, ts, "file:///tmp/input.mp4")
	launcher.next(t, "recovered live health job").complete(t, nil)

	waitFor(t, 2*time.Second, "expected healthy status after ffmpeg recovery", func() bool {
		status, _ := fetchHealth(t, ts)
		return status.Status == "ok" && componentStatus(status, componentFFmpeg) == "ok" && runningProcessCount(srv) == 0
	})
}

func TestHealthDegradedWhenPublishFailsAndRecovers(t *testing.T) {
	if !supportsDirectorySymlink(t) {
		t.Skip("live publishing recovery health uses directory symlink mirrors")
	}
	tempDir := t.TempDir()
	srv, ts, launcher := startStubTranscoder(t, tempDir)

	brokenRoot := filepath.Join(tempDir, "public-broken")
	if err := os.WriteFile(brokenRoot, []byte(""), 0o644); err != nil {
		t.Fatalf("create broken publish root: %v", err)
	}
	srv.publicRoot = brokenRoot

	submitJob(t, ts, "file:///tmp/input.mp4")
	launcher.next(t, "publish failure health job").complete(t, nil)

	waitFor(t, 2*time.Second, "expected degraded health when publish root is broken", func() bool {
		status, code := fetchHealth(t, ts)
		return status.Status == "degraded" && code == http.StatusServiceUnavailable
	})

	status, _ := fetchHealth(t, ts)
	if comp := status.Components[componentPublishing]; comp["status"] != "error" {
		t.Fatalf("expected publishing component error, got %v", comp["status"])
	}

	fixedRoot := filepath.Join(tempDir, "public-fixed")
	if err := os.MkdirAll(fixedRoot, 0o755); err != nil {
		t.Fatalf("create fixed publish root: %v", err)
	}
	srv.publicRoot = fixedRoot

	submitJob(t, ts, "file:///tmp/input.mp4")
	launcher.next(t, "publish recovery health job").complete(t, nil)

	waitFor(t, 2*time.Second, "expected healthy status after publish root repair", func() bool {
		status, code := fetchHealth(t, ts)
		return status.Status == "ok" && code == http.StatusOK && componentStatus(status, componentPublishing) == "ok" && runningProcessCount(srv) == 0
	})
}

func TestHealthDegradedWhenUploadPublishFails(t *testing.T) {
	tempDir := t.TempDir()
	srv, ts, launcher := startStubTranscoder(t, tempDir)

	brokenRoot := filepath.Join(tempDir, "public-broken")
	if err := os.WriteFile(brokenRoot, []byte(""), 0o644); err != nil {
		t.Fatalf("create broken publish root: %v", err)
	}
	srv.publicRoot = brokenRoot

	submitUpload(t, ts, "https://media.example/input.mp4")
	launcher.next(t, "upload publish failure health job").complete(t, nil)

	waitFor(t, 2*time.Second, "expected degraded health when publish root is broken", func() bool {
		status, code := fetchHealth(t, ts)
		return status.Status == "degraded" && code == http.StatusServiceUnavailable
	})

	status, _ := fetchHealth(t, ts)
	if comp := status.Components[componentPublishing]; comp["status"] != "error" {
		t.Fatalf("expected publishing component error, got %v", comp["status"])
	}

	fixedRoot := filepath.Join(tempDir, "public-fixed")
	if err := os.MkdirAll(fixedRoot, 0o755); err != nil {
		t.Fatalf("create fixed publish root: %v", err)
	}
	srv.publicRoot = fixedRoot

	submitUpload(t, ts, "https://media.example/input.mp4")
	launcher.next(t, "upload publish recovery health job").complete(t, nil)

	waitFor(t, 2*time.Second, "expected healthy status after publish root repair", func() bool {
		status, code := fetchHealth(t, ts)
		return status.Status == "ok" && code == http.StatusOK && componentStatus(status, componentPublishing) == "ok" && runningProcessCount(srv) == 0
	})
}

func submitJob(t *testing.T, ts *httptest.Server, origin string) {
	t.Helper()
	renditions := []map[string]any{{"name": "720p", "bitrate": 2800}}
	body, err := json.Marshal(map[string]any{
		"channelId":  "channel-1",
		"sessionId":  "session-1",
		"originUrl":  origin,
		"renditions": renditions,
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/jobs", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("post job: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("unexpected status: %d", resp.StatusCode)
	}
}

func submitUpload(t *testing.T, ts *httptest.Server, source string) {
	t.Helper()
	renditions := []map[string]any{{"name": "720p", "bitrate": 2800}}
	body, err := json.Marshal(map[string]any{
		"channelId":  "channel-1",
		"uploadId":   "upload-1",
		"sourceUrl":  source,
		"filename":   "input.mp4",
		"renditions": renditions,
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/uploads", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("post upload: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("unexpected status: %d", resp.StatusCode)
	}
}

func fetchHealth(t *testing.T, ts *httptest.Server) (healthResponse, int) {
	t.Helper()
	resp, err := ts.Client().Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("healthz request: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	var payload healthResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	return payload, resp.StatusCode
}
