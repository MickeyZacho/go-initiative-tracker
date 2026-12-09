package main

import (
	"net/url"
	"os"
	"strings"

	"golang.org/x/oauth2"
)

// discordEndpoint is Discord's OAuth2 authorisation/token endpoint pair. It is a
// package value only because it is immutable; everything a handler reads that
// can differ between deployments lives on config below.
var discordEndpoint = oauth2.Endpoint{
	AuthURL:  "https://discord.com/api/oauth2/authorize",
	TokenURL: "https://discord.com/api/oauth2/token",
}

// config is the deployment-specific state handlers and middleware need: where
// the frontend lives, which origins may call the API, the Discord OAuth client,
// the key that signs identity cookies, and whether cookies require TLS.
//
// It is built once at startup and handed to newServer, so there is no
// package-level configuration to mutate. That is what makes handler tests safe
// to run in parallel: each test gets its own config (usually testConfig) and
// can vary it without disturbing any other test.
type config struct {
	frontendURL          string
	allowedOrigins       map[string]bool
	allowLoopbackOrigins bool
	discordOAuth         *oauth2.Config
	sessionSecret        []byte
	secureCookies        bool
	// buildVersion is the /version payload, copied from the ldflags-stamped
	// package value at startup so handlers never read that mutable global.
	buildVersion string
}

// newConfig derives the handler configuration from explicit values. Callers
// pass parsed environment values (configFromEnv in production, fixtures in
// tests); deriving the CORS allow-list here keeps "FRONTEND_URL is trusted" in
// one place.
func newConfig(frontendURL string, secureCookies bool, discordOAuth *oauth2.Config, secret []byte, buildVersion string) config {
	frontendURL = strings.TrimRight(frontendURL, "/")
	return config{
		frontendURL:          frontendURL,
		allowedOrigins:       map[string]bool{frontendURL: true},
		allowLoopbackOrigins: isLoopbackURL(frontendURL),
		discordOAuth:         discordOAuth,
		sessionSecret:        secret,
		secureCookies:        secureCookies,
		buildVersion:         buildVersion,
	}
}

// configFromEnv is the production configuration. The defaults match local
// development (Vite on 5173, the API on 8080).
func configFromEnv() config {
	frontendURL := os.Getenv("FRONTEND_URL")
	if frontendURL == "" {
		frontendURL = "http://localhost:5173"
	}
	discordRedirectURL := os.Getenv("DISCORD_REDIRECT_URL")
	if discordRedirectURL == "" {
		discordRedirectURL = "http://localhost:8080/auth/discord/callback"
	}
	return newConfig(
		frontendURL,
		os.Getenv("SECURE_COOKIES") == "true",
		&oauth2.Config{
			ClientID:     os.Getenv("DISCORD_CLIENT_ID"),
			ClientSecret: os.Getenv("DISCORD_CLIENT_SECRET"),
			RedirectURL:  discordRedirectURL,
			Scopes:       []string{"identify"},
			Endpoint:     discordEndpoint,
		},
		loadSessionSecret(),
		version,
	)
}

// isAllowedOrigin reports whether origin is the configured frontend (or, in
// development, any loopback port).
func (srv *server) isAllowedOrigin(origin string) bool {
	origin = strings.TrimSpace(strings.TrimRight(origin, "/"))
	if origin == "" {
		return false
	}
	if srv.cfg.allowedOrigins[origin] {
		return true
	}
	return srv.cfg.allowLoopbackOrigins && isLoopbackOrigin(origin)
}

// isLoopbackOrigin matches http(s) origins on localhost/127.0.0.1 with any port,
// so a dev Vite instance that fell back to 5174 still reaches the API.
func isLoopbackOrigin(origin string) bool {
	for _, prefix := range []string{
		"http://localhost:", "http://127.0.0.1:",
		"https://localhost:", "https://127.0.0.1:",
	} {
		if strings.HasPrefix(origin, prefix) {
			return true
		}
	}
	return false
}

// isLoopbackURL reports whether rawURL points at this machine.
func isLoopbackURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}
