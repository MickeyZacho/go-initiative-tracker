package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every route goes through loggingMiddleware, so the body cap it installs is
// the one guarantee that holds for handlers which decode without their own
// limit.
func TestLoggingMiddlewareCapsRequestBody(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	var readErr error
	handler := srv.loggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, readErr = io.ReadAll(r.Body)
	}))

	oversized := strings.Repeat("x", maxRequestBodyBytes+1)
	req := httptest.NewRequest(http.MethodPost, "/save-character", strings.NewReader(oversized))
	handler.ServeHTTP(httptest.NewRecorder(), req)

	var maxErr *http.MaxBytesError
	if !errors.As(readErr, &maxErr) {
		t.Fatalf("read error = %v, want *http.MaxBytesError", readErr)
	}
}

// A normal-sized body still reaches the handler untouched.
func TestLoggingMiddlewarePassesBodyThrough(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	var got string
	handler := srv.loggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read: %v", err)
		}
		got = string(b)
	}))

	body := `{"name":"Ada"}`
	req := httptest.NewRequest(http.MethodPost, "/save-character", strings.NewReader(body))
	handler.ServeHTTP(httptest.NewRecorder(), req)

	if got != body {
		t.Errorf("handler read %q, want %q", got, body)
	}
}
