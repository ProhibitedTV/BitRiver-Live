package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"syscall"
	"time"

	"bitriver-live/internal/security/mediaurl"
)

var (
	uploadIDPattern = regexp.MustCompile("^[A-Za-z0-9_-]+$")
	mediaQuery      = regexp.MustCompile("^token=[a-f0-9]{32}$")
	errSource       = errors.New("unsupported upload source")
)

// The sole non-public exception is a server-issued capability for this upload.
func managedSource(raw, id string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "http" && u.Host == "bitriver-live:8080" && u.User == nil &&
		u.Fragment == "" && uploadIDPattern.MatchString(id) && u.EscapedPath() == "/api/uploads/"+id+"/media" && mediaQuery.MatchString(u.RawQuery)
}

func allowedSource(raw, id string) bool {
	return mediaurl.ValidExternal(raw) || managedSource(raw, id)
}

func buildUploadPlan(raw, id, dir string, ladder []rendition) (*transcodePlan, error) {
	if !allowedSource(raw, id) {
		return nil, errSource
	}
	plan, err := buildTranscodePlan("fd:", dir, ladder)
	if err != nil {
		return nil, err
	}
	plan.uploadSource = raw
	plan.uploadID = id
	// Only the inherited, seekable input descriptor is available to demuxers.
	// Live RTMP plans have a separate input path.
	plan.args = append([]string{"-nostdin", "-protocol_whitelist", "fd", "-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm"}, plan.args...)
	return plan, nil
}

// ControlContext sees the address selected by the dialer on every attempt,
// including fallback addresses. No second DNS lookup occurs after the check.
func checkDestination(_ context.Context, _ string, address string, _ syscall.RawConn) error {
	dst, err := netip.ParseAddrPort(address)
	if err != nil || dst.Port() != 443 || !mediaurl.Public(dst.Addr()) {
		return errSource
	}
	return nil
}

func sourceClient(managed bool) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if !managed {
		dialer.ControlContext = checkDestination
	}
	return &http.Client{
		Transport:     &http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true, DisableCompression: true, ResponseHeaderTimeout: 15 * time.Second},
		Timeout:       5 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (s *server) runUpload(ctx context.Context, plan *transcodePlan) error {
	raw := plan.uploadSource
	if !allowedSource(raw, plan.uploadID) {
		return errSource
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return errSource
	}
	resp, err := sourceClient(managedSource(raw, plan.uploadID)).Do(req)
	if err != nil {
		return errors.New("fetch upload source failed")
	}
	defer resp.Body.Close()
	const maxBytes = 512 << 20
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxBytes {
		return errors.New("upload source unavailable or too large")
	}
	// Stage outside all published directories, including on restart.
	file, err := os.CreateTemp(s.outputRoot, ".upload-*")
	if err != nil {
		return errors.New("create private upload file failed")
	}
	defer os.Remove(file.Name())
	defer file.Close()
	n, err := io.Copy(file, io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || n == 0 || n > maxBytes {
		return errors.New("invalid or oversized upload source")
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return errors.New("rewind upload failed")
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", plan.args...)
	cmd.Stdin = file
	if err := cmd.Run(); err != nil {
		return errors.New("transcode upload failed")
	}
	return nil
}
