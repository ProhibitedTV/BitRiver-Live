package server

import (
	"net/http"
	"net/url"
	"strings"
)

const (
	defaultFrameAncestors     = "'none'"
	defaultFrameOptions       = "DENY"
	defaultReferrerPolicy     = "no-referrer"
	defaultPermissionsPolicy  = "camera=(), microphone=(), geolocation=()"
	defaultContentTypeOptions = "nosniff"
)

// SecurityConfig controls the HTTP response headers that harden the server
// against clickjacking, MIME sniffing, referrer leakage, and unintended
// resource loading. Zero-valued fields fall back to safe defaults; override the
// ContentSecurityPolicy directive when embedding the app in a trusted host.
type SecurityConfig struct {
	ContentSecurityPolicy string
	FrameAncestors        string
	FrameOptions          string
	ReferrerPolicy        string
	PermissionsPolicy     string
	ContentTypeOptions    string
}

// defaultSecurityConfig returns the default security-header configuration.
func defaultSecurityConfig() SecurityConfig {
	return SecurityConfig{
		ContentSecurityPolicy: defaultContentSecurityPolicy(defaultFrameAncestors),
		FrameAncestors:        defaultFrameAncestors,
		FrameOptions:          defaultFrameOptions,
		ReferrerPolicy:        defaultReferrerPolicy,
		PermissionsPolicy:     defaultPermissionsPolicy,
		ContentTypeOptions:    defaultContentTypeOptions,
	}
}

// withDefaults applies default header values for unset fields.
func (cfg SecurityConfig) withDefaults() SecurityConfig {
	defaults := defaultSecurityConfig()

	if cfg.FrameAncestors == "" {
		cfg.FrameAncestors = defaults.FrameAncestors
	}
	if cfg.ContentSecurityPolicy == "" {
		cfg.ContentSecurityPolicy = defaultContentSecurityPolicy(cfg.FrameAncestors)
	}
	if cfg.FrameOptions == "" {
		cfg.FrameOptions = defaults.FrameOptions
	}
	if cfg.ReferrerPolicy == "" {
		cfg.ReferrerPolicy = defaults.ReferrerPolicy
	}
	if cfg.PermissionsPolicy == "" {
		cfg.PermissionsPolicy = defaults.PermissionsPolicy
	}
	if cfg.ContentTypeOptions == "" {
		cfg.ContentTypeOptions = defaults.ContentTypeOptions
	}

	return cfg
}

// defaultContentSecurityPolicy builds the default Content-Security-Policy value.
func defaultContentSecurityPolicy(frameAncestors string) string {
	return buildContentSecurityPolicy(frameAncestors, false)
}

func defaultViewerContentSecurityPolicy(frameAncestors string, mediaOrigins ...string) string {
	return buildContentSecurityPolicy(frameAncestors, true, mediaOrigins...)
}

func buildContentSecurityPolicy(frameAncestors string, viewer bool, mediaOrigins ...string) string {
	value := frameAncestors
	if value == "" {
		value = defaultFrameAncestors
	}

	scriptSource := "script-src 'self'; "
	mediaSources := []string{"'self'"}
	seen := map[string]struct{}{"'self'": {}}
	for _, raw := range mediaOrigins {
		parsed, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || parsed.User != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			continue
		}
		origin := strings.ToLower(parsed.Scheme) + "://" + parsed.Host
		if _, ok := seen[origin]; ok {
			continue
		}
		seen[origin] = struct{}{}
		mediaSources = append(mediaSources, origin)
	}
	connectSource := strings.Join(mediaSources, " ")
	mediaSource := connectSource
	if viewer {
		scriptSource = "script-src 'self' 'unsafe-inline'; "
		// hls.js attaches a MediaSource object URL to the video element.
		mediaSource += " blob:"
	}

	return "default-src 'self'; " +
		"connect-src " + connectSource + "; " +
		"media-src " + mediaSource + "; " +
		"img-src 'self' data:; " +
		scriptSource +
		"style-src 'self'; " +
		"font-src 'self'; " +
		"object-src 'none'; " +
		"base-uri 'self'; " +
		"frame-ancestors " + value + "; " +
		"form-action 'self'"
}

func viewerRouteRequiresInlineScripts(path string) bool {
	return path == "/viewer" || strings.HasPrefix(path, "/viewer/")
}

// securityHeadersMiddleware sets security headers before invoking the next handler.
func securityHeadersMiddleware(cfg SecurityConfig, next http.Handler) http.Handler {
	effective := cfg.withDefaults()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if effective.ContentSecurityPolicy != "" && !viewerRouteRequiresInlineScripts(r.URL.Path) {
			w.Header().Set("Content-Security-Policy", effective.ContentSecurityPolicy)
		}
		if effective.FrameOptions != "" {
			w.Header().Set("X-Frame-Options", effective.FrameOptions)
		}
		if effective.ContentTypeOptions != "" {
			w.Header().Set("X-Content-Type-Options", effective.ContentTypeOptions)
		}
		if effective.ReferrerPolicy != "" {
			w.Header().Set("Referrer-Policy", effective.ReferrerPolicy)
		}
		if effective.PermissionsPolicy != "" {
			w.Header().Set("Permissions-Policy", effective.PermissionsPolicy)
		}

		next.ServeHTTP(w, r)
	})
}
