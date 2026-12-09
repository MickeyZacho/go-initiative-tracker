package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

// configWithBuildVersion copies testConfig with a different /version payload, so
// the test never touches the ldflags-stamped package variable.
func configWithBuildVersion(buildVersion string) config {
	cfg := testConfig
	cfg.buildVersion = buildVersion
	return cfg
}

// The /version endpoint returns the resolved build version as JSON. It touches
// no DB or DAO, so it needs no mock.
func TestVersionHandlerReturnsVersion(t *testing.T) {
	t.Parallel()
	srv := newTestServerWithConfig(t, configWithBuildVersion("abc1234"))

	rr, req := getReq("/version")
	srv.apiVersionHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var body struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not valid JSON: %v (body: %s)", err, rr.Body.String())
	}
	if body.Version != "abc1234" {
		t.Errorf("version = %q, want %q", body.Version, "abc1234")
	}
}

// When unstamped, resolveVersion falls back to the embedded VCS revision or the
// stamped placeholder — never to an empty string.
func TestResolveVersionFallsBackWhenUnstamped(t *testing.T) {
	t.Parallel()

	got := resolveVersion("dev")
	// In the test binary there's usually no embedded vcs.revision, so this is
	// "dev"; if the toolchain did embed one it'll be a 7-char short hash. Either
	// way it must never be the empty string.
	if got == "" {
		t.Error("resolveVersion(\"dev\") returned empty string")
	}
}
