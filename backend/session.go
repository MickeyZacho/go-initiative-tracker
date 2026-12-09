package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"log"
	"net/http"
	"os"
	"strings"
)

// loadSessionSecret returns the key that signs the identity cookies, so a client
// cannot forge another user's discord_id. It comes from SESSION_SECRET; when
// that is unset (local dev) a random secret is generated, which invalidates
// existing logins on every restart. Production must set SESSION_SECRET to a
// stable, secret value. The result lives on config, never in a package global.
func loadSessionSecret() []byte {
	if s := os.Getenv("SESSION_SECRET"); s != "" {
		return []byte(s)
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		log.Fatalf("failed to generate a session secret: %v", err)
	}
	log.Printf("WARNING: SESSION_SECRET is not set; using an ephemeral secret. Logins will not survive a restart.")
	return secret
}

// signValue returns "value|tag" where tag is the base64url HMAC-SHA256 of value.
func signValue(secret []byte, value string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(value))
	tag := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return value + "|" + tag
}

// verifyValue validates a "value|tag" cookie and returns the value when the tag
// is a correct HMAC. The bool is false for missing, malformed, or forged input,
// so a caller can treat a failed check as "not authenticated".
func verifyValue(secret []byte, signed string) (string, bool) {
	idx := strings.LastIndex(signed, "|")
	if idx < 0 {
		return "", false
	}
	value, tag := signed[:idx], signed[idx+1:]
	got, err := base64.RawURLEncoding.DecodeString(tag)
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(value))
	want := mac.Sum(nil)
	if subtle.ConstantTimeCompare(want, got) != 1 {
		return "", false
	}
	return value, true
}

// signValue signs a cookie value with this server's session secret.
func (srv *server) signValue(value string) string {
	return signValue(srv.cfg.sessionSecret, value)
}

// verifyValue checks a signed cookie value against this server's session secret.
func (srv *server) verifyValue(signed string) (string, bool) {
	return verifyValue(srv.cfg.sessionSecret, signed)
}

// verifiedCookie returns the value of one of the signed identity cookies
// (discord_id, discord_user, discord_avatar), or "" when it is absent, unsigned,
// or forged. Every identity cookie is signed at login, so callers can treat ""
// as "not authenticated" and never have to distinguish the three cases.
func (srv *server) verifiedCookie(r *http.Request, name string) string {
	cookie, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	value, ok := srv.verifyValue(cookie.Value)
	if !ok {
		return ""
	}
	return value
}
