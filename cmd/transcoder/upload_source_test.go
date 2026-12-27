package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUploadSourcePolicy(t *testing.T) {
	managed := "http://bitriver-live:8080/api/uploads/abc/media?token=" + strings.Repeat("a", 32)
	for _, source := range []string{"file:///clip.mp4", "http://media.example/clip", "https://127.0.0.1/clip", managed + "&other=1", strings.Replace(managed, "abc", "different", 1)} {
		if _, err := buildUploadPlan(source, "abc", t.TempDir(), nil); err == nil {
			t.Errorf("unexpected accepted source %q", source)
		}
	}
	for _, source := range []string{managed, "https://media.example/clip?token=secret"} {
		plan, err := buildUploadPlan(source, "abc", t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Join(plan.args, " ")
		if strings.Contains(args, source) || !strings.Contains(args, "-i fd:") || !strings.Contains(args, "-protocol_whitelist fd") || !strings.Contains(args, "-format_whitelist") {
			t.Error("upload input was not confined")
		}
	}
	for _, endpoint := range []string{"10.1.2.3:443", "[::ffff:127.0.0.1]:443", "[fc00::1]:443", "169.254.169.254:443", "100.64.0.1:443", "[64:ff9b::1]:443", "8.8.8.8:80"} {
		if checkDestination(context.Background(), "tcp", endpoint, nil) == nil {
			t.Errorf("allowed %s", endpoint)
		}
	}
	if checkDestination(context.Background(), "tcp", "8.8.8.8:443", nil) != nil {
		t.Error("unexpected public IP rejection")
	}
	if sourceClient(false).CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Error("redirects enabled")
	}
}

func TestHealthOmitsComponentError(t *testing.T) {
	s := &server{}
	s.updateComponent(componentFFmpeg, errSource)
	rec := httptest.NewRecorder()
	s.handleHealthz(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), errSource.Error()) {
		t.Fatal("health should report degradation without details")
	}
}
