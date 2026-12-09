package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	_ "github.com/lib/pq" // Import the PostgreSQL driver
)

// maxRequestBodyBytes caps every request body. The largest legitimate payload is
// a character save or an NPC template (well under 100 KB), so 1 MiB leaves
// headroom while stopping a client from making the server buffer an unbounded
// body. Handlers see a *http.MaxBytesError from their decoder past this limit.
const maxRequestBodyBytes = 1 << 20

func (srv *server) loggingMiddleware(next http.Handler) http.Handler {
	log.Printf("Logging middleware initialized")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" && srv.isAllowedOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		}
		if r.Method == http.MethodOptions {
			if origin != "" && !srv.isAllowedOrigin(origin) {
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

	cfg := configFromEnv()

	connStr := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		dbHost, dbPort, dbUser, dbPassword, dbName, sslmode,
	)
	var errDB error
	db, errDB := sql.Open("postgres", connStr)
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

	log.Printf("Connected to database %s as user %s on host %s:%s", dbName, dbUser, dbHost, dbPort)

	// The DAO set and deployment config live on this server value; nothing
	// handler-scoped is stored in package globals, so tests can build their own
	// server per test (and run them in parallel).
	app := newServer(db, cfg)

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
		Handler:           newRouter(app),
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

func (srv *server) getDiscordIDFromRequest(r *http.Request) string {
	return srv.verifiedCookie(r, "discord_id")
}

func (srv *server) indexHandler(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, srv.cfg.frontendURL, http.StatusSeeOther)
}
