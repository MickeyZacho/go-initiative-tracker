package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"go-initiative-tracker/dao"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	_ "github.com/lib/pq" // Import the PostgreSQL driver
	"golang.org/x/oauth2"
)

var db *sql.DB
var characterDAO dao.CharacterDAO
var npcTemplateDAO dao.NpcTemplateDAO
var encounterCharacterDAO dao.EncounterCharacterDAO
var encounterConditionDAO dao.EncounterConditionDAO
var encounterLedgerDAO dao.EncounterLedgerDAO
var encounterDAO dao.EncounterDAO
var friendshipDAO dao.FriendshipDAO
var userDAO dao.UserDAO
var frontendURL string
var allowedOrigins map[string]bool

// allowLoopbackOrigins is derived from FRONTEND_URL at startup. A loopback
// frontend means development, where the Vite server may land on any free port;
// a real frontend URL means only that exact origin is trusted.
var allowLoopbackOrigins bool

func isAllowedOrigin(origin string) bool {
	origin = strings.TrimSpace(strings.TrimRight(origin, "/"))
	if origin == "" {
		return false
	}
	if allowedOrigins[origin] {
		return true
	}
	return allowLoopbackOrigins && isLoopbackOrigin(origin)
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

var discordEndpoint = oauth2.Endpoint{
	AuthURL:  "https://discord.com/api/oauth2/authorize",
	TokenURL: "https://discord.com/api/oauth2/token",
}

var discordOAuthConfig *oauth2.Config
var secureCookies bool

// maxRequestBodyBytes caps every request body. The largest legitimate payload is
// a character save or an NPC template (well under 100 KB), so 1 MiB leaves
// headroom while stopping a client from making the server buffer an unbounded
// body. Handlers see a *http.MaxBytesError from their decoder past this limit.
const maxRequestBodyBytes = 1 << 20

func initializeApp(db *sql.DB) {
	characterDAO = dao.NewCharacterDAO(db)
	encounterDAO = dao.NewEncounterDAO(db)
	encounterCharacterDAO = dao.NewEncounterCharacterDAO(db)
	encounterConditionDAO = dao.NewEncounterConditionDAO(db)
	encounterLedgerDAO = dao.NewEncounterLedgerDAO(db)
	npcTemplateDAO = dao.NewNpcTemplateDAO(db)
	friendshipDAO = dao.NewFriendshipDAO(db)
	userDAO = dao.NewUserDAO(db)
}

func loggingMiddleware(next http.Handler) http.Handler {
	log.Printf("Logging middleware initialized")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" && isAllowedOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		}
		if r.Method == http.MethodOptions {
			if origin != "" && !isAllowedOrigin(origin) {
				http.Error(w, "Origin not allowed", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		start := time.Now()
		// Cap the body before any handler decodes it. Wrapping rather than
		// rejecting here keeps one consistent "payload too large" path through
		// the existing decoder error handling.
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
		}
		defer func() {
			if err := recover(); err != nil {
				log.Printf("Panic occurred: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
		}()
		log.Printf("Started %s %s", r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
		log.Printf("Completed %s in %v", r.URL.Path, time.Since(start))
	})
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	// Load variables from a local .env file if present. Existing environment
	// variables (e.g. those set by docker-compose) take precedence, so this is
	// purely a convenience for local development.
	if err := godotenv.Load(); err != nil {
		log.Printf("No .env file loaded (%v); relying on environment variables", err)
	}

	dbHost := os.Getenv("DB_HOST")
	dbPort := os.Getenv("DB_PORT")
	dbUser := os.Getenv("DB_USER")
	dbPassword := os.Getenv("DB_PASSWORD")
	dbName := os.Getenv("DB_NAME")
	sslmode := os.Getenv("SSLMODE")
	if sslmode == "" {
		sslmode = "disable"
	}
	frontendURL = os.Getenv("FRONTEND_URL")
	if frontendURL == "" {
		frontendURL = "http://localhost:5173"
	}
	frontendURL = strings.TrimRight(frontendURL, "/")
	secureCookies = os.Getenv("SECURE_COOKIES") == "true"
	initSessionSecret()
	allowedOrigins = map[string]bool{frontendURL: true}
	allowLoopbackOrigins = isLoopbackURL(frontendURL)
	discordRedirectURL := os.Getenv("DISCORD_REDIRECT_URL")
	if discordRedirectURL == "" {
		discordRedirectURL = "http://localhost:8080/auth/discord/callback"
	}

	connStr := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		dbHost, dbPort, dbUser, dbPassword, dbName, sslmode,
	)
	var errDB error
	db, errDB = sql.Open("postgres", connStr)
	if errDB != nil {
		log.Fatalf("Error opening database connection: %v", errDB)
	}
	// sql.Open does not actually connect; verify the database is reachable at
	// startup (with a short retry, since depends_on does not wait for readiness)
	// so we fail fast instead of on the first request.
	if err := waitForDB(db, 15, 2*time.Second); err != nil {
		log.Fatalf("Database not reachable: %v", err)
	}
	// Apply any pending schema migrations before serving, so the running schema
	// always matches what the code expects.
	if err := runMigrations(db); err != nil {
		log.Fatalf("Failed to apply migrations: %v", err)
	}

	discordOAuthConfig = &oauth2.Config{
		ClientID:     os.Getenv("DISCORD_CLIENT_ID"),
		ClientSecret: os.Getenv("DISCORD_CLIENT_SECRET"),
		RedirectURL:  discordRedirectURL,
		Scopes:       []string{"identify"},
		Endpoint:     discordEndpoint,
	}

	log.Printf("Connected to database %s as user %s on host %s:%s", dbName, dbUser, dbHost, dbPort)

	initializeApp(db)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	addr := ":" + port

	// Explicit timeouts guard against slow-client (Slowloris-style) stalls that
	// the zero-value http.Server leaves wide open. WriteTimeout is generous
	// because the OAuth callback makes outbound calls to Discord.
	srv := &http.Server{
		Addr:              addr,
		Handler:           newRouter(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("Server starting on %s", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Server error: %v", err)
		}
	}()

	<-ctx.Done()
	stop()
	log.Printf("Shutdown signal received; draining connections...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Fatalf("Graceful shutdown failed: %v", err)
	}
	log.Printf("Server stopped")
}

// waitForDB pings the database up to attempts times, sleeping delay between
// tries, so startup survives the database coming up a moment after the app.
func waitForDB(db *sql.DB, attempts int, delay time.Duration) error {
	var err error
	for i := range attempts {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err = db.PingContext(ctx)
		cancel()
		if err == nil {
			return nil
		}
		log.Printf("Database not ready (attempt %d/%d): %v", i+1, attempts, err)
		time.Sleep(delay)
	}
	return err
}

func getDiscordIDFromRequest(r *http.Request) string {
	return verifiedCookie(r, "discord_id")
}

func indexHandler(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, frontendURL, http.StatusSeeOther)
}
