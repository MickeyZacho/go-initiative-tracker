package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// configWithOrigins copies testConfig with a different CORS allow-list, so each
// case gets its own server instead of mutating package globals.
func configWithOrigins(origins map[string]bool, loopback bool) config {
	cfg := testConfig
	cfg.allowedOrigins = origins
	cfg.allowLoopbackOrigins = loopback
	return cfg
}

func TestIsAllowedOrigin(t *testing.T) {
	t.Parallel()
	// Production configuration: FRONTEND_URL is the only origin that gets CORS
	// headers, even when a page served from the user's own machine asks.
	prod := newTestServerWithConfig(t, configWithOrigins(
		map[string]bool{"https://tracker.example": true}, false))
	for _, tc := range []struct {
		origin string
		want   bool
	}{
		{"https://tracker.example", true},
		{"https://tracker.example/", true},
		{"http://localhost:5173", false},
		{"http://127.0.0.1:5173", false},
		{"https://evil.example", false},
		{"", false},
	} {
		if got := prod.isAllowedOrigin(tc.origin); got != tc.want {
			t.Errorf("prod isAllowedOrigin(%q) = %v, want %v", tc.origin, got, tc.want)
		}
	}

	// Development configuration: a loopback frontend accepts any loopback port,
	// because Vite moves to 5174 (or 4173 for preview) when 5173 is taken.
	dev := newTestServerWithConfig(t, configWithOrigins(
		map[string]bool{"http://localhost:5173": true}, true))
	for _, tc := range []struct {
		origin string
		want   bool
	}{
		{"http://localhost:5173", true},
		{"http://localhost:5174", true},
		{"http://127.0.0.1:4173", true},
		{"http://localhost.evil.example:5173", false},
		{"https://tracker.example", false},
	} {
		if got := dev.isAllowedOrigin(tc.origin); got != tc.want {
			t.Errorf("dev isAllowedOrigin(%q) = %v, want %v", tc.origin, got, tc.want)
		}
	}
}

func TestIsLoopbackURL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"http://localhost:5173", true},
		{"http://127.0.0.1:4173", true},
		{"https://localhost", true},
		{"https://tracker.example", false},
		{"", false},
		{"not a url", false},
	} {
		if got := isLoopbackURL(tc.url); got != tc.want {
			t.Errorf("isLoopbackURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

// A cross-origin preflight from anywhere but the configured frontend must be
// refused so a third-party page cannot read API responses.
func TestPreflightRejectsDisallowedOrigin(t *testing.T) {
	t.Parallel()
	srv := newTestServerWithConfig(t, configWithOrigins(
		map[string]bool{"https://tracker.example": true}, false))

	handler := srv.loggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler ran for a preflight request")
	}))

	req := httptest.NewRequest(http.MethodOptions, "/characters", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusForbidden)
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin = %q, want empty", got)
	}
}

func TestPreflightEchoesAllowedOrigin(t *testing.T) {
	t.Parallel()
	srv := newTestServerWithConfig(t, configWithOrigins(
		map[string]bool{"https://tracker.example": true}, false))

	handler := srv.loggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler ran for a preflight request")
	}))

	req := httptest.NewRequest(http.MethodOptions, "/characters", nil)
	req.Header.Set("Origin", "https://tracker.example")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusNoContent)
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "https://tracker.example" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "https://tracker.example")
	}
	if got := rr.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Errorf("Access-Control-Allow-Credentials = %q, want %q", got, "true")
	}
}
