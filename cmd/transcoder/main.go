// Command transcoder coordinates FFmpeg-based transcoding jobs.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"bitriver-live/internal/config"
	"bitriver-live/internal/observability/logging"
	"bitriver-live/internal/observability/metrics"
	"bitriver-live/internal/observability/tracing"
	"bitriver-live/internal/security/tokenauth"
	"bitriver-live/internal/serverutil"
)

type rendition struct {
	Name         string `json:"name"`
	ManifestURL  string `json:"manifestUrl"`
	Bitrate      int    `json:"bitrate,omitempty"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	VideoBitrate int    `json:"videoBitrate,omitempty"`
	AudioBitrate int    `json:"audioBitrate,omitempty"`
	VideoProfile string `json:"videoProfile,omitempty"`
}

type job struct {
	ID         string
	ChannelID  string
	SessionID  string
	OriginURL  string
	Renditions []rendition
	OutputPath string
	Playback   string
	CreatedAt  time.Time
	StoppedAt  *time.Time
}

type uploadJob struct {
	ID          string
	ChannelID   string
	UploadID    string
	SourceURL   string
	Filename    string
	Renditions  []rendition
	OutputPath  string
	Playback    string
	CreatedAt   time.Time
	CompletedAt *time.Time
	Error       string
}

type processState struct {
	cmd           *exec.Cmd
	cancel        context.CancelFunc
	done          chan struct{}
	stopRequested atomic.Bool
}

func (p *processState) stop() {
	if p == nil {
		return
	}
	p.stopRequested.Store(true)
	p.cancel()
}

type server struct {
	httpServer      *http.Server
	token           string
	outputRoot      string
	publicRoot      string
	publicBase      string
	liveRetention   time.Duration
	uploadRetention time.Duration
	mu              sync.RWMutex
	jobs            map[string]*job
	uploads         map[string]*uploadJob
	processes       map[string]*processState
	store           *metadataStore
	launchProcess   func(string, *transcodePlan, func(error)) (*processState, error)
	logger          *slog.Logger
	metrics         *metrics.Registry

	healthMu   sync.Mutex
	components map[string]*componentState
}

type componentState struct {
	Status     string    `json:"status"`
	Message    string    `json:"message,omitempty"`
	LastUpdate time.Time `json:"lastUpdate"`
	Failures   int       `json:"failures,omitempty"`
}

// jobLogger performs job logger and propagates validation or dependency failures to the caller.
func (s *server) jobLogger(jobID string, meta *job) *slog.Logger {
	if s == nil || s.logger == nil {
		return nil
	}
	logger := s.logger.With("job_id", jobID)
	if meta != nil {
		if meta.SessionID != "" {
			logger = logger.With("session_id", meta.SessionID)
		}
		if meta.ChannelID != "" {
			logger = logger.With("channel_id", meta.ChannelID)
		}
	}
	return logger
}

// uploadLogger performs upload logger and propagates validation or dependency failures to the caller.
func (s *server) uploadLogger(jobID string, meta *uploadJob) *slog.Logger {
	if s == nil || s.logger == nil {
		return nil
	}
	logger := s.logger.With("job_id", jobID)
	if meta != nil {
		if meta.UploadID != "" {
			logger = logger.With("upload_id", meta.UploadID)
		}
		if meta.ChannelID != "" {
			logger = logger.With("channel_id", meta.ChannelID)
		}
	}
	return logger
}

func (s *server) processLogger(jobID string) *slog.Logger {
	if s == nil || s.logger == nil {
		return nil
	}
	s.mu.RLock()
	liveMeta := s.jobs[jobID]
	uploadMeta := s.uploads[jobID]
	s.mu.RUnlock()
	switch {
	case liveMeta != nil:
		return s.jobLogger(jobID, liveMeta)
	case uploadMeta != nil:
		return s.uploadLogger(jobID, uploadMeta)
	default:
		return s.logger.With("job_id", jobID)
	}
}

// logAuthFailure logs auth failure details for observability without mutating runtime state.
func logAuthFailure(logger *slog.Logger, r *http.Request, reason string) {
	if logger == nil || r == nil {
		return
	}
	logger.Warn("authorization failed",
		"reason", reason,
		"remote_addr", r.RemoteAddr,
		"path", r.URL.Path,
	)
}

// updateComponent updates component and returns an error when validation or persistence fails.
func (s *server) updateComponent(name string, err error) {
	if s == nil {
		return
	}
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	if s.components == nil {
		s.components = make(map[string]*componentState)
	}
	state := s.components[name]
	if state == nil {
		state = &componentState{}
		s.components[name] = state
	}
	state.LastUpdate = time.Now().UTC()
	if err != nil {
		state.Status = "error"
		state.Message = err.Error()
		state.Failures++
	} else {
		state.Status = "ok"
		state.Message = ""
	}
}

// componentSnapshot performs component snapshot and propagates validation or dependency failures to the caller.
func (s *server) componentSnapshot() map[string]*componentState {
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	out := make(map[string]*componentState, len(s.components))
	for k, v := range s.components {
		if v == nil {
			continue
		}
		clone := *v
		clone.Message = ""
		out[k] = &clone
	}
	return out
}

type metadataStore struct {
	root string
}

type jobRequest struct {
	ChannelID  string          `json:"channelId"`
	SessionID  string          `json:"sessionId"`
	OriginURL  string          `json:"originUrl"`
	Renditions json.RawMessage `json:"renditions"`
}

type jobResponse struct {
	JobID      string          `json:"jobId"`
	JobIDs     []string        `json:"jobIds"`
	Renditions json.RawMessage `json:"renditions"`
}

type uploadRequest struct {
	ChannelID  string          `json:"channelId"`
	UploadID   string          `json:"uploadId"`
	SourceURL  string          `json:"sourceUrl"`
	Filename   string          `json:"filename"`
	Renditions json.RawMessage `json:"renditions"`
}

type uploadResponse struct {
	JobID       string          `json:"jobId"`
	PlaybackURL string          `json:"playbackUrl"`
	Renditions  json.RawMessage `json:"renditions"`
}

type uploadStatusResponse struct {
	JobID  string `json:"jobId"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

const (
	componentFFmpeg     = "ffmpeg"
	componentPublishing = "publishing"
)

// main parses configuration, initializes runtime dependencies, and runs the process until shutdown.
func main() {
	env := config.LoadEnvironment()
	runtimeCfg, err := config.LoadTranscoderFromEnv(env)
	if err != nil {
		logger := logging.WithComponent(logging.Init(logging.Config{Format: string(logging.FormatJSON)}), "transcoder")
		logger.Error(err.Error())
		os.Exit(1)
	}
	bind := runtimeCfg.Bind
	logger := logging.WithComponent(logging.Init(logging.Config{Format: string(logging.FormatJSON)}), "transcoder")
	registry := metrics.NewRegistry()
	otelEndpoint := runtimeCfg.OTELEndpoint
	otelSampleRatio := parseSampleRatio(
		runtimeCfg.OTELSampleRatio,
		runtimeCfg.OTELSamplerArg,
		logger,
	)
	tracingProvider := tracing.NewProvider(tracing.Config{
		ServiceName: "bitriver-transcoder",
		Environment: runtimeCfg.Environment,
		Endpoint:    otelEndpoint,
		SampleRatio: otelSampleRatio,
		Logger:      logger,
	})
	tracing.SetDefault(tracingProvider.Tracer())
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tracingProvider.Shutdown(shutdownCtx); err != nil {
			logger.Warn("trace exporter shutdown failed", "error", err)
		}
	}()
	srv, err := newServerFromConfig(runtimeCfg, logger, registry)
	if err != nil {
		logger.Error("initialise server", "error", err)
		os.Exit(1)
	}

	httpServer := &http.Server{
		Addr:              bind,
		Handler:           srv.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	srv.httpServer = httpServer

	logger.Info("ffmpeg job controller listening", "bind", bind)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv.startRetentionWorker(ctx)

	if err := serverutil.Run(ctx, serverutil.Config{
		Server:          httpServer,
		ShutdownTimeout: 10 * time.Second,
	}); err != nil {
		logger.Error("server error", "error", err)
		os.Exit(1)
	}
	logger.Info("ffmpeg job controller stopped")
}

// newServer builds and returns server using the supplied dependencies.
func newServer(token, outputRoot string, logger *slog.Logger, registry *metrics.Registry) (*server, error) {
	env := config.LoadEnvironment()
	publicBase := strings.TrimSpace(env.Get("BITRIVER_TRANSCODER_PUBLIC_BASE_URL"))
	if publicBase == "" {
		return nil, fmt.Errorf("BITRIVER_TRANSCODER_PUBLIC_BASE_URL must be configured before starting the transcoder")
	}
	publicDir := strings.TrimSpace(env.Get("BITRIVER_TRANSCODER_PUBLIC_DIR"))
	if publicDir == "" {
		publicDir = filepath.Join(outputRoot, "public")
	}
	cfg := config.TranscoderConfig{Token: token, OutputRoot: outputRoot, PublicBaseURL: publicBase, PublicDir: publicDir}
	return newServerFromConfig(cfg, logger, registry)
}

func newServerFromConfig(cfg config.TranscoderConfig, logger *slog.Logger, registry *metrics.Registry) (*server, error) {
	store, err := newMetadataStore(cfg.OutputRoot)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	if registry == nil {
		registry = metrics.NewRegistry()
	}
	jobs, uploads, err := store.Load()
	if err != nil {
		return nil, err
	}
	absMirror, err := filepath.Abs(cfg.PublicDir)
	if err != nil {
		return nil, fmt.Errorf("resolve public mirror: %w", err)
	}
	if err := os.MkdirAll(absMirror, 0o755); err != nil {
		return nil, fmt.Errorf("prepare public mirror: %w", err)
	}
	for _, sub := range []string{"live", "uploads"} {
		if err := os.MkdirAll(filepath.Join(absMirror, sub), 0o755); err != nil {
			return nil, fmt.Errorf("prepare public mirror: %w", err)
		}
	}
	srv := &server{
		token:           cfg.Token,
		outputRoot:      store.root,
		publicBase:      cfg.PublicBaseURL,
		publicRoot:      absMirror,
		liveRetention:   cfg.LiveRetention,
		uploadRetention: cfg.UploadRetention,
		jobs:            jobs,
		uploads:         uploads,
		processes:       make(map[string]*processState),
		store:           store,
		logger:          logger,
		metrics:         registry,
		components:      make(map[string]*componentState),
	}
	srv.launchProcess = srv.startFFmpeg
	srv.updateComponent(componentFFmpeg, nil)
	srv.updateComponent(componentPublishing, nil)
	srv.restoreActiveProcesses()
	return srv, nil
}

// routes performs routes and propagates validation or dependency failures to the caller.
func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", s.metrics.Handler())
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/v1/jobs", s.handleJobs)
	mux.HandleFunc("/v1/jobs/", s.handleJobByID)
	mux.HandleFunc("/v1/uploads", s.handleUploads)
	mux.HandleFunc("/v1/uploads/", s.handleUploadByID)

	handler := http.Handler(mux)
	if s.metrics != nil {
		handler = s.metrics.Middleware(handler)
	} else {
		handler = metrics.HTTPMiddleware(nil, handler)
	}
	handler = tracing.HTTPMiddleware(tracing.Default(), handler)

	return logging.RequestLogger(logging.RequestLoggerConfig{Logger: s.logger})(handler)
}

// startRetentionWorker starts retention worker and returns an error when startup or dependency checks fail.
func (s *server) startRetentionWorker(ctx context.Context) {
	if s == nil || (s.liveRetention <= 0 && s.uploadRetention <= 0) {
		return
	}
	const sweepInterval = 30 * time.Minute
	go func() {
		s.runRetentionSweep(time.Now().UTC())
		ticker := time.NewTicker(sweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.runRetentionSweep(now.UTC())
			}
		}
	}()
}

// runRetentionSweep runs retention sweep and exits when the work completes or a dependency fails.
func (s *server) runRetentionSweep(now time.Time) {
	if s == nil {
		return
	}
	sweepLogger := s.logger
	if sweepLogger == nil {
		sweepLogger = slog.Default()
	}
	if s.liveRetention > 0 {
		if err := s.cleanupLiveArtifacts(now); err != nil {
			sweepLogger.Warn("live retention sweep failed", "error", err)
		}
	}
	if s.uploadRetention > 0 {
		if err := s.cleanupUploadArtifacts(now); err != nil {
			sweepLogger.Warn("upload retention sweep failed", "error", err)
		}
	}
}

// cleanupLiveArtifacts performs cleanup live artifacts and propagates validation or dependency failures to the caller.
func (s *server) cleanupLiveArtifacts(now time.Time) error {
	root := filepath.Join(s.outputRoot, "live")
	jobs := make(map[string]*job)
	if err := loadJobMetadata(root, jobs); err != nil {
		return err
	}
	cutoff := now.Add(-s.liveRetention)
	for id, meta := range jobs {
		if meta == nil || meta.StoppedAt == nil || meta.StoppedAt.After(cutoff) {
			continue
		}
		outputDir := strings.TrimSpace(meta.OutputPath)
		if outputDir == "" {
			outputDir = filepath.Join(root, id)
		}
		if err := os.RemoveAll(outputDir); err != nil {
			return err
		}
		if err := s.removeLiveMirror(id); err != nil {
			return err
		}
	}
	return nil
}

// cleanupUploadArtifacts performs cleanup upload artifacts and propagates validation or dependency failures to the caller.
func (s *server) cleanupUploadArtifacts(now time.Time) error {
	root := filepath.Join(s.outputRoot, "uploads")
	uploads := make(map[string]*uploadJob)
	if err := loadUploadMetadata(root, uploads); err != nil {
		return err
	}
	cutoff := now.Add(-s.uploadRetention)
	for id, meta := range uploads {
		if meta == nil || meta.CompletedAt == nil || meta.CompletedAt.After(cutoff) {
			continue
		}
		outputDir := strings.TrimSpace(meta.OutputPath)
		if outputDir == "" {
			outputDir = filepath.Join(root, id)
		}
		if err := os.RemoveAll(outputDir); err != nil {
			return err
		}
		if s.publicRoot != "" {
			if err := os.RemoveAll(filepath.Join(s.publicRoot, "uploads", id)); err != nil {
				return err
			}
		}
	}
	return nil
}

// restoreActiveProcesses performs restore active processes and propagates validation or dependency failures to the caller.
func (s *server) restoreActiveProcesses() {
	for id, jb := range s.jobs {
		if jb == nil {
			continue
		}
		jobLogger := s.jobLogger(id, jb)
		if jb.StoppedAt != nil {
			if err := s.removeLiveMirror(id); err != nil {
				if jobLogger != nil {
					jobLogger.Warn("cleanup live mirror", "error", err)
				}
			}
			continue
		}
		outputDir := jb.OutputPath
		if strings.TrimSpace(outputDir) == "" {
			outputDir = filepath.Join(s.outputRoot, "live", jb.ID)
		}
		plan, err := buildTranscodePlan(jb.OriginURL, outputDir, jb.Renditions)
		if err != nil {
			if jobLogger != nil {
				jobLogger.Error("resume job", "error", err)
			}
			s.updateComponent(componentFFmpeg, err)
			continue
		}
		proc, err := s.launchProcess(id, plan, s.makeJobExitHandler(id))
		if err != nil {
			if jobLogger != nil {
				jobLogger.Error("restart job", "error", err)
			}
			s.updateComponent(componentFFmpeg, err)
			metrics.TranscoderJobFailed("live")
			continue
		}
		s.updateComponent(componentFFmpeg, nil)
		metrics.TranscoderJobStarted("live")
		jb.Renditions = cloneRenditions(plan.renditions)
		jb.OutputPath = plan.outputDir
		jb.Playback = plan.master
		s.processes[id] = proc
		if err := s.store.SaveJob(jb); err != nil {
			if jobLogger != nil {
				jobLogger.Error("persist job", "error", err)
			}
		}
		if err := s.publishLive(jb); err != nil {
			if jobLogger != nil {
				jobLogger.Error("publish live job", "error", err)
			}
			s.updateComponent(componentPublishing, err)
		}
	}
	for id, up := range s.uploads {
		if up == nil || up.CompletedAt != nil {
			continue
		}
		uploadLogger := s.uploadLogger(id, up)
		outputDir := up.OutputPath
		if strings.TrimSpace(outputDir) == "" {
			outputDir = filepath.Join(s.outputRoot, "uploads", up.ID)
		}
		plan, err := buildUploadPlan(up.SourceURL, up.UploadID, outputDir, up.Renditions)
		if err != nil {
			if uploadLogger != nil {
				uploadLogger.Error("resume upload", "error", err)
			}
			s.updateComponent(componentFFmpeg, err)
			continue
		}
		plan.registered = make(chan struct{})
		proc, err := s.launchProcess(id, plan, s.makeUploadExitHandler(id))
		if err != nil {
			if uploadLogger != nil {
				uploadLogger.Error("restart upload", "error", err)
			}
			s.updateComponent(componentFFmpeg, err)
			metrics.TranscoderJobFailed("upload")
			continue
		}
		s.updateComponent(componentFFmpeg, nil)
		metrics.TranscoderJobStarted("upload")
		up.Renditions = cloneRenditions(plan.renditions)
		up.OutputPath = plan.outputDir
		up.Playback = plan.master
		s.processes[id] = proc
		if err := s.store.SaveUpload(up); err != nil {
			if uploadLogger != nil {
				uploadLogger.Error("persist upload", "error", err)
			}
		}
		close(plan.registered)
	}
}

// authorize performs authorize and propagates validation or dependency failures to the caller.
func (s *server) authorize(r *http.Request) bool {
	header := r.Header.Get("Authorization")
	token, status := tokenauth.ParseBearerHeader(header)
	switch status {
	case tokenauth.BearerHeaderMissing:
		logAuthFailure(s.logger, r, "missing_authorization")
		return false
	case tokenauth.BearerHeaderInvalid:
		logAuthFailure(s.logger, r, "invalid_scheme")
		return false
	case tokenauth.BearerHeaderTokenMissing:
		logAuthFailure(s.logger, r, "invalid_token")
		return false
	case tokenauth.BearerHeaderValid:
		if tokenauth.ConstantTimeEqual(s.token, token) {
			return true
		}
		logAuthFailure(s.logger, r, "invalid_token")
		return false
	default:
		logAuthFailure(s.logger, r, "invalid_scheme")
		return false
	}
}

// handleHealthz routes and serves healthz requests, writing HTTP errors for invalid input or backend failures.
func (s *server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	components := s.componentSnapshot()
	status := "ok"
	code := http.StatusOK
	for _, comp := range components {
		if comp != nil && comp.Status != "ok" {
			status = "degraded"
			code = http.StatusServiceUnavailable
			break
		}
	}
	s.mu.RLock()
	running := len(s.processes)
	s.mu.RUnlock()
	payload := map[string]any{
		"status":      status,
		"components":  components,
		"runningJobs": running,
	}
	s.writeJSON(w, code, payload)
}

// handleJobs routes and serves jobs requests, writing HTTP errors for invalid input or backend failures.
func (s *server) handleJobs(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracing.Default().StartSpan(r.Context(), "transcoder.jobs.create")
	if span != nil {
		defer span.End()
	}
	r = r.WithContext(ctx)
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req jobRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		metrics.TranscoderJobFailed("live")
		if span != nil {
			span.RecordError(err)
		}
		return
	}
	if strings.TrimSpace(req.ChannelID) == "" || strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.OriginURL) == "" {
		http.Error(w, "channelId, sessionId, and originUrl are required", http.StatusBadRequest)
		metrics.TranscoderJobFailed("live")
		if span != nil {
			span.RecordError(errors.New("missing required fields"))
		}
		return
	}
	if span != nil {
		span.AddAttributes(
			tracing.StringAttr("channel.id", req.ChannelID),
			tracing.StringAttr("session.id", req.SessionID),
			tracing.StringAttr("origin.url", req.OriginURL),
		)
	}
	renditions, err := decodeRenditions(req.Renditions)
	if err != nil {
		http.Error(w, "invalid renditions", http.StatusBadRequest)
		metrics.TranscoderJobFailed("live")
		if span != nil {
			span.RecordError(err)
		}
		return
	}
	if span != nil {
		span.AddAttributes(tracing.StringAttr("renditions", renditionsLabel(renditions)))
	}

	jobID := newID("live")
	plan, err := buildTranscodePlan(req.OriginURL, filepath.Join(s.outputRoot, "live", jobID), renditions)
	if err != nil {
		http.Error(w, "unable to prepare transcode", http.StatusInternalServerError)
		metrics.TranscoderJobFailed("live")
		if span != nil {
			span.RecordError(err)
		}
		return
	}

	meta := &job{
		ID:         jobID,
		ChannelID:  req.ChannelID,
		SessionID:  req.SessionID,
		OriginURL:  req.OriginURL,
		Renditions: cloneRenditions(plan.renditions),
		OutputPath: plan.outputDir,
		Playback:   plan.master,
		CreatedAt:  time.Now().UTC(),
	}
	jobLogger := s.jobLogger(jobID, meta)

	s.mu.Lock()
	s.jobs[jobID] = meta
	s.mu.Unlock()

	proc, err := s.launchProcess(jobID, plan, s.makeJobExitHandler(jobID))
	if err != nil {
		s.mu.Lock()
		delete(s.jobs, jobID)
		s.mu.Unlock()
		http.Error(w, "failed to start ffmpeg", http.StatusInternalServerError)
		s.updateComponent(componentFFmpeg, err)
		metrics.TranscoderJobFailed("live")
		if span != nil {
			span.RecordError(err)
		}
		return
	}

	s.mu.Lock()
	s.processes[jobID] = proc
	s.mu.Unlock()

	if err := s.store.SaveJob(meta); err != nil {
		s.mu.Lock()
		delete(s.jobs, jobID)
		delete(s.processes, jobID)
		s.mu.Unlock()
		proc.cancel()
		<-proc.done
		http.Error(w, "failed to persist job", http.StatusInternalServerError)
		s.updateComponent(componentPublishing, err)
		metrics.TranscoderJobFailed("live")
		if span != nil {
			span.RecordError(err)
		}
		return
	}

	metrics.TranscoderJobStarted("live")
	s.updateComponent(componentFFmpeg, nil)

	if err := s.publishLive(meta); err != nil {
		if jobLogger != nil {
			jobLogger.Warn("publish live job", "error", err)
		}
		s.updateComponent(componentPublishing, err)
	} else {
		s.updateComponent(componentPublishing, nil)
	}

	publicRenditions := cloneRenditions(plan.renditions)
	for i := range publicRenditions {
		rel := relativeLocation(plan.outputDir, publicRenditions[i].ManifestURL)
		if rel == "" {
			rel = filepath.ToSlash(filepath.Base(filepath.FromSlash(publicRenditions[i].ManifestURL)))
		}
		publicRenditions[i].ManifestURL = s.publicLiveURL(jobID, rel)
	}

	resp := jobResponse{
		JobID:      jobID,
		JobIDs:     []string{jobID},
		Renditions: encodeRenditions(publicRenditions),
	}
	s.writeJSON(w, http.StatusCreated, resp)
}

// handleJobByID routes and serves job by id requests, writing HTTP errors for invalid input or backend failures.
func (s *server) handleJobByID(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracing.Default().StartSpan(r.Context(), "transcoder.jobs.delete")
	if span != nil {
		defer span.End()
	}
	r = r.WithContext(ctx)
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	id := strings.TrimPrefix(r.URL.Path, "/v1/jobs/")
	if id == "" {
		http.NotFound(w, r)
		return
	}
	if span != nil {
		span.AddAttributes(tracing.StringAttr("job.id", id))
	}

	s.mu.RLock()
	meta, ok := s.jobs[id]
	proc := s.processes[id]
	s.mu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	if span != nil {
		span.AddAttributes(
			tracing.StringAttr("channel.id", meta.ChannelID),
			tracing.StringAttr("session.id", meta.SessionID),
		)
	}
	jobLogger := s.jobLogger(id, meta)

	if proc != nil {
		proc.stop()
		select {
		case <-proc.done:
		case <-time.After(15 * time.Second):
			if jobLogger != nil {
				jobLogger.Warn("timeout waiting for job to stop")
			}
		}
	}

	now := time.Now().UTC()
	meta.StoppedAt = &now
	if err := s.store.SaveJob(meta); err != nil {
		if jobLogger != nil {
			jobLogger.Error("persist stopped job", "error", err)
		}
		if span != nil {
			span.RecordError(err)
		}
	}
	if err := s.removeLiveMirror(id); err != nil {
		if jobLogger != nil {
			jobLogger.Warn("cleanup live mirror", "error", err)
		}
		if span != nil {
			span.RecordError(err)
		}
	}

	s.mu.Lock()
	delete(s.jobs, id)
	delete(s.processes, id)
	s.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

// handleUploads routes and serves uploads requests, writing HTTP errors for invalid input or backend failures.
func (s *server) handleUploads(w http.ResponseWriter, r *http.Request) {
	ctx, span := tracing.Default().StartSpan(r.Context(), "transcoder.uploads.create")
	if span != nil {
		defer span.End()
	}
	r = r.WithContext(ctx)
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req uploadRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		metrics.TranscoderJobFailed("upload")
		if span != nil {
			span.RecordError(err)
		}
		return
	}
	if strings.TrimSpace(req.ChannelID) == "" || strings.TrimSpace(req.UploadID) == "" || strings.TrimSpace(req.SourceURL) == "" {
		http.Error(w, "channelId, uploadId, and sourceUrl are required", http.StatusBadRequest)
		metrics.TranscoderJobFailed("upload")
		if span != nil {
			span.RecordError(errors.New("missing required fields"))
		}
		return
	}
	if span != nil {
		span.AddAttributes(
			tracing.StringAttr("channel.id", req.ChannelID),
			tracing.StringAttr("upload.id", req.UploadID),
		)
	}
	renditions, err := decodeRenditions(req.Renditions)
	if err != nil {
		http.Error(w, "invalid renditions", http.StatusBadRequest)
		metrics.TranscoderJobFailed("upload")
		if span != nil {
			span.RecordError(err)
		}
		return
	}
	if span != nil {
		span.AddAttributes(tracing.StringAttr("renditions", renditionsLabel(renditions)))
	}

	if !allowedSource(req.SourceURL, req.UploadID) {
		http.Error(w, "unsupported upload source", http.StatusBadRequest)
		metrics.TranscoderJobFailed("upload")
		return
	}
	jobID := newID("upload")
	plan, err := buildUploadPlan(req.SourceURL, req.UploadID, filepath.Join(s.outputRoot, "uploads", jobID), renditions)
	if err != nil {
		http.Error(w, "unable to prepare transcode", http.StatusInternalServerError)
		metrics.TranscoderJobFailed("upload")
		return
	}

	meta := &uploadJob{
		ID:         jobID,
		ChannelID:  req.ChannelID,
		UploadID:   req.UploadID,
		SourceURL:  req.SourceURL,
		Filename:   req.Filename,
		Renditions: cloneRenditions(plan.renditions),
		OutputPath: plan.outputDir,
		Playback:   plan.master,
		CreatedAt:  time.Now().UTC(),
	}

	s.mu.Lock()
	s.uploads[jobID] = meta
	s.mu.Unlock()

	plan.registered = make(chan struct{})
	proc, err := s.launchProcess(jobID, plan, s.makeUploadExitHandler(jobID))
	if err != nil {
		s.mu.Lock()
		delete(s.uploads, jobID)
		s.mu.Unlock()
		http.Error(w, "failed to start ffmpeg", http.StatusInternalServerError)
		s.updateComponent(componentFFmpeg, err)
		metrics.TranscoderJobFailed("upload")
		return
	}

	s.mu.Lock()
	s.processes[jobID] = proc
	s.mu.Unlock()

	if err := s.store.SaveUpload(meta); err != nil {
		s.mu.Lock()
		delete(s.uploads, jobID)
		delete(s.processes, jobID)
		s.mu.Unlock()
		proc.cancel()
		<-proc.done
		http.Error(w, "failed to persist upload", http.StatusInternalServerError)
		s.updateComponent(componentPublishing, err)
		metrics.TranscoderJobFailed("upload")
		return
	}

	metrics.TranscoderJobStarted("upload")
	s.updateComponent(componentFFmpeg, nil)
	close(plan.registered)

	publicRenditions := cloneRenditions(plan.renditions)
	playback := meta.Playback
	if s.publicBase != "" {
		masterRel := relativeLocation(plan.outputDir, plan.master)
		if masterRel == "" {
			masterRel = "index.m3u8"
		}
		playback = s.publicUploadURL(jobID, masterRel)
		for i := range publicRenditions {
			rel := relativeLocation(plan.outputDir, publicRenditions[i].ManifestURL)
			if rel == "" {
				rel = filepath.ToSlash(filepath.Base(filepath.FromSlash(publicRenditions[i].ManifestURL)))
			}
			publicRenditions[i].ManifestURL = s.publicUploadURL(jobID, rel)
		}
	}
	resp := uploadResponse{
		JobID:       jobID,
		PlaybackURL: playback,
		Renditions:  encodeRenditions(publicRenditions),
	}
	s.writeJSON(w, http.StatusAccepted, resp)
}

func (s *server) handleUploadByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/uploads/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}

	s.mu.RLock()
	meta, ok := s.uploads[id]
	if !ok || meta == nil {
		s.mu.RUnlock()
		http.NotFound(w, r)
		return
	}
	completed := meta.CompletedAt != nil
	jobErr := strings.TrimSpace(meta.Error)
	s.mu.RUnlock()

	status := "running"
	switch {
	case jobErr != "":
		status = "failed"
	case completed:
		status = "completed"
	}
	s.writeJSON(w, http.StatusOK, uploadStatusResponse{
		JobID:  id,
		Status: status,
		Error:  jobErr,
	})
}

// makeJobExitHandler performs make job exit handler and propagates validation or dependency failures to the caller.
func (s *server) makeJobExitHandler(id string) func(error) {
	return func(err error) {
		now := time.Now().UTC()
		var meta *job
		s.mu.Lock()
		if j, ok := s.jobs[id]; ok {
			if j.StoppedAt == nil {
				j.StoppedAt = &now
			}
			meta = j
			delete(s.jobs, id)
		}
		delete(s.processes, id)
		s.mu.Unlock()
		jobLogger := s.jobLogger(id, meta)
		if meta != nil {
			if saveErr := s.store.SaveJob(meta); saveErr != nil {
				if jobLogger != nil {
					jobLogger.Error("persist job", "error", saveErr)
				}
			}
		}
		if err := s.removeLiveMirror(id); err != nil {
			if jobLogger != nil {
				jobLogger.Warn("cleanup live mirror", "error", err)
			}
			s.updateComponent(componentPublishing, err)
		}
		if err != nil {
			s.updateComponent(componentFFmpeg, err)
			metrics.TranscoderJobFailed("live")
			return
		}
		s.updateComponent(componentFFmpeg, nil)
		metrics.TranscoderJobCompleted("live")
	}
}

// makeUploadExitHandler performs make upload exit handler and propagates validation or dependency failures to the caller.
func (s *server) makeUploadExitHandler(id string) func(error) {
	return func(err error) {
		now := time.Now().UTC()
		var meta *uploadJob
		s.mu.Lock()
		if up, ok := s.uploads[id]; ok {
			if err != nil {
				up.Error = err.Error()
			}
			meta = up
		}
		delete(s.processes, id)
		s.mu.Unlock()
		uploadLogger := s.uploadLogger(id, meta)
		completionErr := err
		if completionErr == nil && meta != nil {
			if publishErr := s.publishUpload(meta); publishErr != nil {
				if uploadLogger != nil {
					uploadLogger.Warn("publish upload", "error", publishErr)
				}
				s.updateComponent(componentPublishing, publishErr)
				completionErr = fmt.Errorf("publish upload: %w", publishErr)
			} else {
				s.updateComponent(componentPublishing, nil)
			}
		}
		if meta != nil {
			s.mu.Lock()
			if meta.CompletedAt == nil {
				meta.CompletedAt = &now
			}
			if completionErr != nil {
				meta.Error = completionErr.Error()
			}
			s.mu.Unlock()
		}
		if meta != nil {
			if saveErr := s.store.SaveUpload(meta); saveErr != nil {
				if uploadLogger != nil {
					uploadLogger.Error("persist upload", "error", saveErr)
				}
			}
		}
		if completionErr != nil {
			s.updateComponent(componentFFmpeg, completionErr)
			metrics.TranscoderJobFailed("upload")
			return
		}
		s.updateComponent(componentFFmpeg, nil)
		metrics.TranscoderJobCompleted("upload")
	}
}

// decodeRenditions performs decode renditions and propagates validation or dependency failures to the caller.
func decodeRenditions(raw json.RawMessage) ([]rendition, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var payload []rendition
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	out := make([]rendition, len(payload))
	copy(out, payload)
	return out, nil
}

// encodeRenditions performs encode renditions and propagates validation or dependency failures to the caller.
func encodeRenditions(r []rendition) json.RawMessage {
	if len(r) == 0 {
		return json.RawMessage("[]")
	}
	data, err := json.Marshal(r)
	if err != nil {
		return json.RawMessage("[]")
	}
	return data
}

// cloneRenditions performs clone renditions and propagates validation or dependency failures to the caller.
func cloneRenditions(src []rendition) []rendition {
	if len(src) == 0 {
		return nil
	}
	out := make([]rendition, len(src))
	copy(out, src)
	return out
}

type transcodePlan struct {
	registered   chan struct{}
	uploadSource string
	uploadID     string
	args         []string
	renditions   []rendition
	outputDir    string
	master       string
}

// buildTranscodePlan builds transcode plan from runtime state used by downstream handlers.
func buildTranscodePlan(input, outputDir string, ladder []rendition) (*transcodePlan, error) {
	if strings.TrimSpace(input) == "" {
		return nil, fmt.Errorf("input source is required")
	}
	if strings.TrimSpace(outputDir) == "" {
		return nil, fmt.Errorf("output directory is required")
	}
	absDir, err := filepath.Abs(outputDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return nil, err
	}

	updated := make([]rendition, len(ladder))
	copy(updated, ladder)
	if len(updated) == 0 {
		updated = append(updated, rendition{Name: "720p", Bitrate: 2800})
	}

	count := len(updated)
	master := filepath.ToSlash(filepath.Join(absDir, "index.m3u8"))
	variantNames := make([]string, count)
	videoBitrates := make([]int, count)
	audioBitrates := make([]int, count)
	widths := make([]int, count)
	heights := make([]int, count)
	profiles := make([]string, count)

	filters := make([]string, 0, count+1)
	splitLabels := make([]string, count)
	if count > 1 {
		for idx := range updated {
			splitLabels[idx] = fmt.Sprintf("splitv%d", idx)
		}
		filters = append(filters, fmt.Sprintf("[0:v]split=%d[%s]", count, strings.Join(splitLabels, "][")))
	}

	used := make(map[string]int)
	for idx := range updated {
		base := sanitizeName(updated[idx].Name)
		if base == "" {
			base = fmt.Sprintf("variant-%d", idx)
		}
		countForBase := used[base]
		name := base
		if countForBase > 0 {
			name = fmt.Sprintf("%s-%d", base, countForBase)
		}
		used[base] = countForBase + 1
		if err := os.MkdirAll(filepath.Join(absDir, name), 0o755); err != nil {
			return nil, err
		}

		width, height := resolveDimensions(updated[idx].Name)
		widths[idx] = width
		heights[idx] = height
		profile := videoProfileForHeight(height)
		profiles[idx] = profile

		videoTarget := updated[idx].Bitrate
		if videoTarget <= 0 {
			videoTarget = defaultVideoBitrate(height)
		}
		audioTarget := defaultAudioBitrate(videoTarget)
		totalBitrate := videoTarget + audioTarget

		updated[idx].Width = width
		updated[idx].Height = height
		updated[idx].VideoBitrate = videoTarget
		updated[idx].AudioBitrate = audioTarget
		updated[idx].VideoProfile = profile
		updated[idx].Bitrate = totalBitrate
		updated[idx].ManifestURL = filepath.ToSlash(filepath.Join(absDir, name, "index.m3u8"))

		inputLabel := "[0:v]"
		if count > 1 {
			inputLabel = fmt.Sprintf("[%s]", splitLabels[idx])
		}
		filters = append(filters, fmt.Sprintf("%s%s[v%d]", inputLabel, buildScaleFilter(width, height), idx))

		variantNames[idx] = name
		videoBitrates[idx] = videoTarget
		audioBitrates[idx] = audioTarget
	}

	args := []string{
		"-y",
		"-i", input,
	}
	if len(filters) > 0 {
		args = append(args, "-filter_complex", strings.Join(filters, ";"))
	}

	for idx := range updated {
		args = append(args, "-map", fmt.Sprintf("[v%d]", idx))
		args = append(args, "-map", "0:a:0?")
	}

	args = append(args, "-preset", "veryfast", "-pix_fmt", "yuv420p")

	for idx := range updated {
		stream := strconv.Itoa(idx)
		videoTarget := videoBitrates[idx]
		audioTarget := audioBitrates[idx]
		maxRate := int(math.Round(float64(videoTarget) * 1.08))
		if maxRate <= videoTarget {
			maxRate = videoTarget + 1
		}
		args = append(args,
			"-c:v:"+stream, "libx264",
			"-profile:v:"+stream, profiles[idx],
			"-b:v:"+stream, fmt.Sprintf("%dk", videoTarget),
			"-maxrate:v:"+stream, fmt.Sprintf("%dk", maxRate),
			"-bufsize:v:"+stream, fmt.Sprintf("%dk", videoTarget*2),
			"-g:v:"+stream, "48",
			"-keyint_min:v:"+stream, "48",
			"-sc_threshold:v:"+stream, "0",
		)
		args = append(args,
			"-c:a:"+stream, "aac",
			"-b:a:"+stream, fmt.Sprintf("%dk", audioTarget),
			"-ac:a:"+stream, "2",
			"-ar:a:"+stream, "48000",
		)
	}

	segmentPattern := filepath.ToSlash(filepath.Join(absDir, "%v", "segment_%06d.ts"))
	varStreamMap := make([]string, 0, len(updated))
	for idx := range updated {
		entry := fmt.Sprintf("v:%d,a:%d,name:%s", idx, idx, variantNames[idx])
		varStreamMap = append(varStreamMap, entry)
	}

	args = append(args,
		"-f", "hls",
		"-hls_time", "4",
		"-hls_list_size", "6",
		"-hls_flags", "delete_segments+program_date_time+independent_segments",
		"-master_pl_name", "index.m3u8",
		"-hls_segment_filename", segmentPattern,
		"-var_stream_map", strings.Join(varStreamMap, " "),
		filepath.ToSlash(filepath.Join(absDir, "%v", "index.m3u8")),
	)

	return &transcodePlan{
		args:       args,
		renditions: updated,
		outputDir:  absDir,
		master:     master,
	}, nil
}

// startFFmpeg starts ffmpeg and returns an error when startup or dependency checks fail.
func (s *server) startFFmpeg(jobID string, plan *transcodePlan, onExit func(error)) (*processState, error) {
	if plan == nil {
		return nil, fmt.Errorf("transcode plan is required")
	}
	ctx, cancel := context.WithCancel(context.Background())
	if plan.uploadSource != "" {
		proc := &processState{cancel: cancel, done: make(chan struct{})}
		go func() {
			defer close(proc.done)
			defer cancel()
			// Wait for the initial metadata write before reporting a fast failure.
			if plan.registered != nil {
				select {
				case <-plan.registered:
				case <-ctx.Done():
					return
				}
			}
			err := s.runUpload(ctx, plan)
			if onExit != nil {
				onExit(err)
			}
		}()
		return proc, nil
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", plan.args...)
	processLogger := s.processLogger(jobID)
	cmd.Stdout = newLogWriter(jobID, "stdout", processLogger)
	cmd.Stderr = newLogWriter(jobID, "stderr", processLogger)
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	proc := &processState{cmd: cmd, cancel: cancel, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		requestedStop := proc.stopRequested.Load()
		if processLogger != nil {
			switch {
			case requestedStop:
				processLogger.Info("ffmpeg stopped")
			case err != nil:
				processLogger.Error("ffmpeg exited", "error", err)
			default:
				processLogger.Info("ffmpeg completed")
			}
		}
		if onExit != nil {
			if requestedStop {
				onExit(nil)
			} else {
				onExit(err)
			}
		}
		cancel()
		close(proc.done)
	}()
	return proc, nil
}

type logWriter struct {
	prefix string
	logger *slog.Logger
}

// newLogWriter builds and returns log writer using the supplied dependencies.
func newLogWriter(jobID, stream string, logger *slog.Logger) *logWriter {
	if logger != nil && stream != "" {
		logger = logger.With("stream", stream)
	}
	return &logWriter{prefix: fmt.Sprintf("[%s][%s] ", jobID, stream), logger: logger}
}

// Write performs write and returns an error when dependent systems reject the operation.
func (w *logWriter) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		idx := bytes.IndexByte(p, '\n')
		var line []byte
		if idx == -1 {
			line = p
			p = nil
		} else {
			line = p[:idx]
			p = p[idx+1:]
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if w.logger != nil {
			w.logger.Info("ffmpeg output", "line", string(line))
		}
	}
	return total, nil
}

// sanitizeName performs sanitize name and propagates validation or dependency failures to the caller.
func sanitizeName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "variant"
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return "variant"
	}
	return b.String()
}

var resolutionPattern = regexp.MustCompile(`(?i)(\d{3,4})p`)

// resolveDimensions resolves dimensions from flags and environment values, returning validation errors when incompatible settings are provided.
func resolveDimensions(name string) (int, int) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return 1280, 720
	}
	parts := strings.Split(trimmed, "x")
	if len(parts) == 2 {
		if w, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil && w > 0 {
			if h, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil && h > 0 {
				return ensureEven(w), ensureEven(h)
			}
		}
	}
	if match := resolutionPattern.FindStringSubmatch(trimmed); len(match) == 2 {
		if h, err := strconv.Atoi(match[1]); err == nil && h > 0 {
			height := ensureEven(h)
			width := ensureEven(int(math.Round(float64(height) * 16.0 / 9.0)))
			if width <= 0 {
				width = 1280
			}
			return width, height
		}
	}
	return 1280, 720
}

// buildScaleFilter builds scale filter from runtime state used by downstream handlers.
func buildScaleFilter(width, height int) string {
	if width <= 0 || height <= 0 {
		width = 1280
		height = 720
	}
	width = ensureEven(width)
	height = ensureEven(height)
	return fmt.Sprintf("scale=w=%d:h=%d:force_original_aspect_ratio=decrease,setsar=1,pad=%d:%d:(ow-iw)/2:(oh-ih)/2", width, height, width, height)
}

// ensureEven performs ensure even and propagates validation or dependency failures to the caller.
func ensureEven(value int) int {
	if value%2 != 0 {
		return value + 1
	}
	if value <= 0 {
		return 2
	}
	return value
}

// defaultVideoBitrate returns the default video bitrate for the current runtime mode.
func defaultVideoBitrate(height int) int {
	switch {
	case height >= 1080:
		return 6000
	case height >= 720:
		return 4000
	case height >= 540:
		return 3000
	case height >= 480:
		return 2200
	case height >= 360:
		return 1200
	case height >= 240:
		return 700
	default:
		return 500
	}
}

// defaultAudioBitrate returns the default audio bitrate for the current runtime mode.
func defaultAudioBitrate(videoBitrate int) int {
	switch {
	case videoBitrate >= 5000:
		return 192
	case videoBitrate >= 3000:
		return 160
	case videoBitrate >= 1500:
		return 128
	case videoBitrate >= 800:
		return 96
	case videoBitrate > 0:
		return 64
	default:
		return 0
	}
}

// videoProfileForHeight performs video profile for height and propagates validation or dependency failures to the caller.
func videoProfileForHeight(height int) string {
	switch {
	case height >= 1080:
		return "high"
	case height >= 720:
		return "high"
	case height >= 480:
		return "main"
	default:
		return "baseline"
	}
}

// newMetadataStore builds and returns metadata store using the supplied dependencies.
func newMetadataStore(root string) (*metadataStore, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("output root is required")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	for _, sub := range []string{"live", "uploads"} {
		if err := os.MkdirAll(filepath.Join(absRoot, sub), 0o755); err != nil {
			return nil, err
		}
	}
	return &metadataStore{root: absRoot}, nil
}

// Load performs load and returns an error when dependent systems reject the operation.
func (m *metadataStore) Load() (map[string]*job, map[string]*uploadJob, error) {
	jobs := make(map[string]*job)
	uploads := make(map[string]*uploadJob)
	if err := loadJobMetadata(filepath.Join(m.root, "live"), jobs); err != nil {
		return nil, nil, err
	}
	if err := loadUploadMetadata(filepath.Join(m.root, "uploads"), uploads); err != nil {
		return nil, nil, err
	}
	return jobs, uploads, nil
}

// SaveJob performs save job and returns an error when dependent systems reject the operation.
func (m *metadataStore) SaveJob(j *job) error {
	if j == nil {
		return nil
	}
	dir := filepath.Join(m.root, "live", j.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if j.OutputPath == "" {
		j.OutputPath = dir
	}
	return writeJSONFile(filepath.Join(dir, "metadata.json"), j)
}

// SaveUpload performs save upload and returns an error when dependent systems reject the operation.
func (m *metadataStore) SaveUpload(u *uploadJob) error {
	if u == nil {
		return nil
	}
	dir := filepath.Join(m.root, "uploads", u.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if u.OutputPath == "" {
		u.OutputPath = dir
	}
	return writeJSONFile(filepath.Join(dir, "metadata.json"), u)
}

// loadJobMetadata performs load job metadata and propagates validation or dependency failures to the caller.
func loadJobMetadata(root string, dest map[string]*job) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		metaPath := filepath.Join(root, entry.Name(), "metadata.json")
		data, err := os.ReadFile(metaPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("read job metadata %s: %w", metaPath, err)
		}
		var j job
		if err := json.Unmarshal(data, &j); err != nil {
			return fmt.Errorf("decode job metadata %s: %w", metaPath, err)
		}
		if j.ID == "" {
			j.ID = entry.Name()
		}
		if j.OutputPath == "" {
			j.OutputPath = filepath.Join(root, entry.Name())
		}
		if j.Playback == "" {
			j.Playback = filepath.ToSlash(filepath.Join(j.OutputPath, "index.m3u8"))
		}
		dest[j.ID] = &j
	}
	return nil
}

// loadUploadMetadata performs load upload metadata and propagates validation or dependency failures to the caller.
func loadUploadMetadata(root string, dest map[string]*uploadJob) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		metaPath := filepath.Join(root, entry.Name(), "metadata.json")
		data, err := os.ReadFile(metaPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("read upload metadata %s: %w", metaPath, err)
		}
		var u uploadJob
		if err := json.Unmarshal(data, &u); err != nil {
			return fmt.Errorf("decode upload metadata %s: %w", metaPath, err)
		}
		if u.ID == "" {
			u.ID = entry.Name()
		}
		if u.OutputPath == "" {
			u.OutputPath = filepath.Join(root, entry.Name())
		}
		if u.Playback == "" {
			u.Playback = filepath.ToSlash(filepath.Join(u.OutputPath, "index.m3u8"))
		}
		dest[u.ID] = &u
	}
	return nil
}

// publishLive performs publish live and propagates validation or dependency failures to the caller.
func (s *server) publishLive(j *job) error {
	if s.publicBase == "" || j == nil {
		return nil
	}
	if strings.TrimSpace(j.ID) == "" {
		return fmt.Errorf("job id missing")
	}
	src := strings.TrimSpace(j.OutputPath)
	if src == "" {
		return fmt.Errorf("output path missing")
	}
	absSrc, err := filepath.Abs(src)
	if err != nil {
		return fmt.Errorf("resolve live output: %w", err)
	}
	dest := filepath.Join(s.publicRoot, "live", j.ID)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("prepare live mirror: %w", err)
	}
	if info, err := os.Lstat(dest); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			existing, linkErr := os.Readlink(dest)
			if linkErr == nil {
				if absExisting, absErr := filepath.Abs(existing); absErr == nil && absExisting == absSrc {
					return nil
				}
			}
		}
		if removeErr := os.Remove(dest); removeErr != nil {
			if !errors.Is(removeErr, os.ErrNotExist) {
				if removeAllErr := os.RemoveAll(dest); removeAllErr != nil {
					return fmt.Errorf("clear existing live mirror: %w", removeAllErr)
				}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat live mirror: %w", err)
	}
	if err := createLiveMirror(absSrc, dest); err != nil {
		return fmt.Errorf("create live mirror: %w", err)
	}
	return nil
}

func createLiveMirror(src string, dest string) error {
	if err := os.Symlink(src, dest); err == nil {
		return nil
	} else if runtime.GOOS == "windows" {
		if junctionErr := createWindowsDirectoryJunction(dest, src); junctionErr == nil {
			return nil
		} else {
			return fmt.Errorf("symlink: %w (junction fallback failed: %v)", err, junctionErr)
		}
	} else {
		return err
	}
}

func createWindowsDirectoryJunction(linkPath string, targetPath string) error {
	cmd := exec.Command(windowsCommandInterpreter(), "/c", "mklink", "/J", linkPath, targetPath)
	output, err := cmd.CombinedOutput()
	if err != nil {
		trimmed := strings.TrimSpace(string(output))
		if trimmed == "" {
			return err
		}
		return fmt.Errorf("%w: %s", err, trimmed)
	}
	return nil
}

func windowsCommandInterpreter() string {
	for _, key := range []string{"COMSPEC", "ComSpec"} {
		if command := strings.TrimSpace(os.Getenv(key)); command != "" {
			return command
		}
	}
	if systemRoot := strings.TrimSpace(os.Getenv("SystemRoot")); systemRoot != "" {
		return filepath.Join(systemRoot, "System32", "cmd.exe")
	}
	return "cmd.exe"
}

// removeLiveMirror performs remove live mirror and propagates validation or dependency failures to the caller.
func (s *server) removeLiveMirror(jobID string) error {
	if s.publicBase == "" || strings.TrimSpace(jobID) == "" {
		return nil
	}
	dest := filepath.Join(s.publicRoot, "live", jobID)
	if err := os.Remove(dest); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if removeAllErr := os.RemoveAll(dest); removeAllErr != nil {
			return fmt.Errorf("remove live mirror: %w", removeAllErr)
		}
	}
	return nil
}

// publishUpload performs publish upload and propagates validation or dependency failures to the caller.
func (s *server) publishUpload(up *uploadJob) error {
	if s.publicBase == "" || up == nil {
		return nil
	}
	if strings.HasPrefix(strings.TrimSpace(up.Playback), s.publicBase) {
		return nil
	}
	src := strings.TrimSpace(up.OutputPath)
	if src == "" {
		return fmt.Errorf("output path missing")
	}
	dest := filepath.Join(s.publicRoot, "uploads", up.ID)
	if err := os.RemoveAll(dest); err != nil {
		return fmt.Errorf("clear publish target: %w", err)
	}
	if err := copyDirectory(src, dest); err != nil {
		return fmt.Errorf("mirror upload: %w", err)
	}
	relMaster := "index.m3u8"
	if local := strings.TrimSpace(up.Playback); local != "" {
		if rel, err := filepath.Rel(src, filepath.FromSlash(local)); err == nil && rel != "." {
			relMaster = filepath.ToSlash(rel)
		}
	}
	up.Playback = s.publicUploadURL(up.ID, relMaster)
	for i := range up.Renditions {
		local := filepath.FromSlash(up.Renditions[i].ManifestURL)
		rel, err := filepath.Rel(src, local)
		if err != nil {
			rel = filepath.Base(local)
		}
		up.Renditions[i].ManifestURL = s.publicUploadURL(up.ID, filepath.ToSlash(rel))
	}
	return nil
}

// publicLiveURL performs public live url and propagates validation or dependency failures to the caller.
func (s *server) publicLiveURL(jobID, rel string) string {
	if s.publicBase == "" {
		return ""
	}
	return joinURL(s.publicBase, "live", jobID, rel)
}

// publicUploadURL performs public upload url and propagates validation or dependency failures to the caller.
func (s *server) publicUploadURL(jobID, rel string) string {
	if s.publicBase == "" {
		return ""
	}
	return joinURL(s.publicBase, "uploads", jobID, rel)
}

// relativeLocation performs relative location and propagates validation or dependency failures to the caller.
func relativeLocation(baseDir, target string) string {
	base := strings.TrimSpace(baseDir)
	trimmed := strings.TrimSpace(target)
	if base == "" || trimmed == "" {
		return ""
	}
	converted := filepath.FromSlash(trimmed)
	rel, err := filepath.Rel(base, converted)
	if err != nil {
		return filepath.ToSlash(filepath.Base(converted))
	}
	if rel == "." {
		return filepath.ToSlash(filepath.Base(converted))
	}
	return filepath.ToSlash(rel)
}

// joinURL performs join url and propagates validation or dependency failures to the caller.
func joinURL(base string, parts ...string) string {
	trimmed := strings.TrimRight(base, "/")
	addition := path.Join(parts...)
	if addition == "." {
		addition = ""
	}
	if addition == "" {
		return trimmed
	}
	if trimmed == "" {
		return "/" + strings.TrimLeft(addition, "/")
	}
	return trimmed + "/" + strings.TrimLeft(addition, "/")
}

// copyDirectory performs copy directory and propagates validation or dependency failures to the caller.
func copyDirectory(src, dst string) error {
	return filepath.WalkDir(src, func(current string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, current)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			mode := fs.FileMode(0o755)
			if info, infoErr := d.Info(); infoErr == nil {
				mode = info.Mode()
			}
			return os.MkdirAll(target, mode.Perm())
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("symlinks not supported: %s", current)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := os.Open(current)
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			_ = in.Close()
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			_ = in.Close()
			return err
		}
		if err := out.Close(); err != nil {
			_ = in.Close()
			return err
		}
		return in.Close()
	})
}

// writeJSONFile writes jsonfile to the active response or stream and surfaces encode or I/O failures.
func writeJSONFile(path string, payload any) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "meta-*.tmp")
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(tmp)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(payload); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// writeJSON writes json to the active response or stream and surfaces encode or I/O failures.
func (s *server) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		if s != nil && s.logger != nil {
			s.logger.Error("encode response", "error", err)
		}
	}
}

// newID builds and returns id using the supplied dependencies.
func newID(prefix string) string {
	return prefix + "-" + rand.Text()
}

// parseSampleRatio parses sample ratio and returns an error when the input is malformed.
func parseSampleRatio(value string, otelSamplerArg string, logger *slog.Logger) float64 {
	raw := strings.TrimSpace(value)
	if raw == "" {
		raw = strings.TrimSpace(otelSamplerArg)
	}
	if raw == "" {
		return 1
	}
	parsed, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		if logger != nil {
			logger.Warn("invalid OTEL sample ratio", "value", raw, "error", err)
		}
		return 1
	}
	if parsed < 0 {
		return 0
	}
	if parsed > 1 {
		return 1
	}
	if parsed == 0 {
		return 1
	}
	return parsed
}

// renditionsLabel performs renditions label and propagates validation or dependency failures to the caller.
func renditionsLabel(renditions []rendition) string {
	if len(renditions) == 0 {
		return ""
	}
	names := make([]string, 0, len(renditions))
	for _, rendition := range renditions {
		if rendition.Name != "" {
			names = append(names, rendition.Name)
		}
	}
	return strings.Join(names, ",")
}
