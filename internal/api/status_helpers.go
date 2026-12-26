package api

import (
	"context"
	"net/http"
	"strings"
	"time"
)

type statusCheck struct {
	Name        string    `json:"name"`
	Category    string    `json:"category"`
	Status      string    `json:"status"`
	Detail      string    `json:"detail,omitempty"`
	Remediation string    `json:"remediation"`
	CheckedAt   time.Time `json:"checkedAt"`
}

type logHint struct {
	Label   string `json:"label"`
	Command string `json:"command"`
}

type statusResponse struct {
	Status         string        `json:"status"`
	CheckedAt      time.Time     `json:"checkedAt"`
	Checks         []statusCheck `json:"checks"`
	RecentFailures []statusCheck `json:"recentFailures"`
	LogHints       []logHint     `json:"logHints"`
}

// Status combines readiness, ingest health, and backing store/queue checks into
// a single operator-friendly payload.
func (h *Handler) Status(w http.ResponseWriter, r *http.Request) {
	r, span := h.startSpan(r, "api.status")
	if span != nil {
		defer span.End()
	}
	ctx := r.Context()
	checkedAt := time.Now().UTC()

	components, _, _ := h.componentHealth(ctx)
	checks := make([]statusCheck, 0, len(components)+3)
	for _, component := range components {
		checks = append(checks, componentStatusCheck(component, checkedAt))
	}

	ingestChecks, ingestCheckedAt := h.ingestStatusChecks(ctx, checkedAt)
	checks = append(checks, ingestChecks...)
	if !ingestCheckedAt.IsZero() {
		checkedAt = ingestCheckedAt
	}

	payload := statusResponse{
		Status:         aggregateStatus(checks),
		CheckedAt:      checkedAt,
		Checks:         checks,
		RecentFailures: recentFailures(checks),
		LogHints:       defaultLogHints(),
	}

	WriteJSON(w, http.StatusOK, payload)
}

// ingestStatusChecks performs ingest status checks and propagates validation or dependency failures to the caller.
func (h *Handler) ingestStatusChecks(ctx context.Context, fallback time.Time) ([]statusCheck, time.Time) {
	if h.systemService() == nil {
		return nil, time.Time{}
	}

	snapshot, recordedAt := h.ingestHealthSnapshot(ctx, true)
	checkedAt := fallback
	if !recordedAt.IsZero() {
		checkedAt = recordedAt
	}

	checks := make([]statusCheck, 0, len(snapshot))
	for _, entry := range snapshot {
		checks = append(checks, statusCheck{
			Name:        entry.Component,
			Category:    "ingest",
			Status:      normalizeStatus(entry.Status, entry.Detail),
			Detail:      entry.Detail,
			Remediation: remediationFor(entry.Component),
			CheckedAt:   checkedAt,
		})
	}

	return checks, checkedAt
}

// componentStatusCheck performs component status check and propagates validation or dependency failures to the caller.
func componentStatusCheck(component componentStatus, checkedAt time.Time) statusCheck {
	return statusCheck{
		Name:        component.Component,
		Category:    "core",
		Status:      normalizeStatus(component.Status, component.Error),
		Detail:      component.Error,
		Remediation: remediationFor(component.Component),
		CheckedAt:   checkedAt,
	}
}

// normalizeStatus performs normalize status and propagates validation or dependency failures to the caller.
func normalizeStatus(status, detail string) string {
	switch strings.ToLower(status) {
	case "ok", "ready":
		return "ready"
	case "disabled", "unknown":
		return "degraded"
	case "degraded", "warning":
		if detail != "" {
			return "down"
		}
		return "degraded"
	default:
		if detail != "" {
			return "down"
		}
		return "degraded"
	}
}

// aggregateStatus performs aggregate status and propagates validation or dependency failures to the caller.
func aggregateStatus(checks []statusCheck) string {
	overall := "ready"
	degraded := false
	for _, check := range checks {
		switch check.Status {
		case "down":
			return "down"
		case "degraded":
			degraded = true
		}
	}
	if degraded {
		return "degraded"
	}
	return overall
}

// recentFailures performs recent failures and propagates validation or dependency failures to the caller.
func recentFailures(checks []statusCheck) []statusCheck {
	degraded := make([]statusCheck, 0)
	for _, check := range checks {
		if check.Status != "ready" {
			degraded = append(degraded, check)
		}
	}
	return degraded
}

// remediationFor performs remediation for and propagates validation or dependency failures to the caller.
func remediationFor(component string) string {
	key := strings.ToLower(strings.TrimSpace(component))
	switch key {
	case "datastore":
		return "Check Postgres health and the API connection in BITRIVER_LIVE_POSTGRES_DSN. Verify database migrations completed."
	case "sessions":
		return "Check the session database connection. BITRIVER_LIVE_SESSION_POSTGRES_DSN defaults to the API database."
	case "rate_limiter":
		return "Check Redis health and the address configured in BITRIVER_LIVE_RATE_REDIS_ADDR."
	case "chat_queue":
		return "Check Redis health and BITRIVER_LIVE_CHAT_QUEUE_REDIS_ADDR. Verify that the chat queue and Redis passwords match."
	case "srs":
		return "Check SRS and its controller. Verify the encoder can reach the configured RTMP port."
	case "ovenmediaengine":
		return "Check OME startup and the rendered configuration. Test playback from a second browser."
	case "transcoder":
		return "Check the transcoder logs, free disk space and write access to the media directory."
	case "ingest":
		return "Verify the ingest endpoints in .env and refresh status before starting OBS."
	default:
		return "Review the service logs below, then refresh status."
	}
}

// defaultLogHints returns the default log hints for the current runtime mode.
func defaultLogHints() []logHint {
	const logs = "docker compose --env-file .env -f deploy/docker-compose.yml logs --tail=100 "
	return []logHint{
		{Label: "API and viewer", Command: logs + "bitriver-live viewer"},
		{Label: "Ingest and playback", Command: logs + "srs srs-controller ome transcoder"},
		{Label: "Storage and chat", Command: logs + "postgres postgres-migrations redis"},
	}
}
