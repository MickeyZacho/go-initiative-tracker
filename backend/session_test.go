package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// srvWithSecret is a test server configured with a specific cookie-signing key,
// so each case gets its own server instead of mutating a package global.
func srvWithSecret(t *testing.T, secret []byte) *server {
	t.Helper()
	cfg := testConfig
	cfg.sessionSecret = secret
	return newTestServerWithConfig(t, cfg)
}

func TestSignVerifyRoundTrip(t *testing.T) {
	t.Parallel()
	srv := srvWithSecret(t, []byte("test-secret"))

	signed := srv.signValue("123456789")
	got, ok := srv.verifyValue(signed)
	if !ok {
		t.Fatal("verifyValue rejected a value it just signed")
	}
	if got != "123456789" {
		t.Errorf("round-tripped value = %q, want %q", got, "123456789")
	}
}

func TestVerifyRejectsTamperedValue(t *testing.T) {
	t.Parallel()
	srv := srvWithSecret(t, []byte("test-secret"))

	signed := srv.signValue("111")
	// Swap the value while keeping the original tag: the id an attacker wants
	// to impersonate, with a signature that no longer matches it.
	forged := "999" + signed[len("111"):]
	if _, ok := srv.verifyValue(forged); ok {
		t.Error("verifyValue accepted a value whose signature does not match")
	}
}

func TestVerifyRejectsUnsignedAndMalformed(t *testing.T) {
	t.Parallel()
	srv := srvWithSecret(t, []byte("test-secret"))

	cases := []string{
		"",                 // empty
		"123456789",        // no tag at all (a pre-signing raw id)
		"123|not-base64!!", // tag not decodable
		"123|",             // empty tag
	}
	for _, c := range cases {
		if _, ok := srv.verifyValue(c); ok {
			t.Errorf("verifyValue accepted malformed input %q", c)
		}
	}
}

func TestVerifyRejectsForeignSecret(t *testing.T) {
	t.Parallel()
	signer := srvWithSecret(t, []byte("secret-a"))
	signed := signer.signValue("123")

	// A token minted under a different secret must not validate.
	verifier := srvWithSecret(t, []byte("secret-b"))
	if _, ok := verifier.verifyValue(signed); ok {
		t.Error("verifyValue accepted a token signed with a different secret")
	}
}

func TestVerifiedCookie(t *testing.T) {
	t.Parallel()
	srv := srvWithSecret(t, []byte("test-secret"))

	req := func(name, value string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if value != "" {
			r.AddCookie(&http.Cookie{Name: name, Value: value})
		}
		return r
	}

	// A cookie this process signed reads back as its plain value.
	if got := srv.verifiedCookie(req("discord_user", srv.signValue("Ada Lovelace")), "discord_user"); got != "Ada Lovelace" {
		t.Errorf("verifiedCookie(signed) = %q, want %q", got, "Ada Lovelace")
	}

	// An unsigned value (a pre-signing cookie, or a hand-set one) is rejected.
	if got := srv.verifiedCookie(req("discord_user", "Mallory"), "discord_user"); got != "" {
		t.Errorf("verifiedCookie(unsigned) = %q, want \"\"", got)
	}

	// Changing the value while keeping the original tag is rejected too.
	value, tag, _ := strings.Cut(srv.signValue("Ada"), "|")
	if got := srv.verifiedCookie(req("discord_user", "Mallory|"+tag), "discord_user"); got != "" {
		t.Errorf("verifiedCookie(forged tag) = %q, want \"\" (value was %q)", got, value)
	}

	// A cookie that isn't there at all reads as "".
	if got := srv.verifiedCookie(req("discord_user", ""), "discord_user"); got != "" {
		t.Errorf("verifiedCookie(absent) = %q, want \"\"", got)
	}
}
