# Go Initiative Tracker

> [!NOTE]
> **AI disclaimer:** This project was built with heavy use of AI coding tools.
> Most of the code, tests and docs were AI-generated, and not all of it has been
> reviewed by a human.

A web-based initiative tracker for tabletop role-playing games. A Go (`net/http`)
backend exposes a JSON API over PostgreSQL; a React 19 + Material UI frontend
(built with Vite) consumes it.

## Features

- **Characters** — a reusable library of player characters (name, AC, to-hit
  modifier, max HP) that can be dropped into any encounter.
- **Encounters** — per-encounter initiative, current HP, temp HP, conditions and
  the active turn, with no server-side "selected encounter" state.
- **NPC templates** — reusable monsters/NPCs (plus an SRD import) that can be
  added to an encounter in batches, auto-numbered and initiative-rolled.
- **Combat tracking** — initiative order, next/previous turn
  (<kbd>Space</kbd> = next turn), give-turn, reactions, death saves and
  concentration checks. Type `-7` in the HP field to deal damage, `+5` to heal.
- **Combat log** — a per-encounter ledger of turns, damage, healing, conditions
  and reactions, streamed live over SSE.
- **Hidden combatants** — stage monsters that players can't see, optionally
  arriving automatically at a chosen round.
- **Player view** — share an encounter with friends, who see the turn order and
  coarse enemy health (`Healthy`/`Wounded`/`Bloodied`/`Down`) instead of exact
  numbers. The DM can preview that view.
- **Discord login** — optional OAuth2 sign-in scopes characters, encounters and
  templates to the logged-in user.
- **Theming** — accent/palette preferences persist per user.

## Documentation

| Document | Contents |
| --- | --- |
| [docs/architecture.md](docs/architecture.md) | Request path and the `/api` rewrite, backend layering, auth/roles, SSE, DAO sentinel errors, migrations, frontend structure, testing |
| [docs/api.md](docs/api.md) | Every endpoint: method, path, role, body, responses and status codes |
| [docs/player-view.md](docs/player-view.md) | What shared members see, hidden combatants and the reveal rules |
| [DEPLOY.md](DEPLOY.md) | Self-hosted production deploy (Docker + Cloudflare Tunnel) |

## Repository layout

```
go-initiative-tracker/
  backend/                  # Go API server (module: go-initiative-tracker)
    main.go                 #   bootstrap: DB, migrations, config, server
    server.go, config.go    #   server value (DAOs + config); env-derived config
    routes.go               #   route table (Go 1.22 method patterns)
    auth.go, session.go     #   Discord OAuth2, signed cookies, /me, /logout
    authz.go                #   owner/member checks, JSON error helper
    events.go               #   in-memory pub/sub + SSE endpoint
    player_view.go          #   server-side redaction for shared members
    combat_log.go           #   writes ledger rows as combat happens
    *_handlers.go           #   handlers by topic (characters, encounters, combat, …)
    migrations.go           #   embedded goose migrations, applied at startup
    migrations/             #   versioned, additive schema changes (NNNNN_name.sql)
    dao/                    #   one file per table/concern: interface + impl + NewXxxDAO
    cmd/import-srd/         #   one-off SRD monster import command
  frontend/                 # React + Vite single-page app
    src/components/         #   screens and combat pieces
    src/hooks/              #   data fetching and combat screen logic
    src/lib/                #   pure helpers with unit tests
  docs/                     # architecture, API and player-view references
  caddy/                    # reverse proxy image (Caddyfile + Dockerfile)
  start.sql                 # PostgreSQL baseline schema + seed (fresh DB only)
  docker-compose.dev.yml    # hot-reloading dev stack (air + vite)
  docker-compose.prod.yml   # production stack (db, backend, frontend, caddy, tunnel)
  .env.example              # documented environment variables
```

## Quick start (Docker, recommended)

The dev compose file runs Postgres (seeded from `start.sql`), the Go backend with
hot reload (`air`), and the Vite dev server.

```bash
cp .env.example .env   # fill in DISCORD_* and DB_PASSWORD
docker compose -f docker-compose.dev.yml up --build
```

- Frontend: <http://localhost:5173>
- Backend API: <http://localhost:8080>

> The dev image is Go 1.25, so `air` is pinned to v1.66.1 (v1.67+ needs Go ≥ 1.26).

## Manual setup

### Prerequisites

- Go 1.25+
- Node.js 22 (20+ works)
- PostgreSQL 18 (16+ works)

### 1. Database

Create a database and load the schema + seed data:

```bash
createdb initiative_db
psql -d initiative_db -f start.sql
```

`start.sql` is a **fresh-database baseline** only. Schema changes made after it
are additive goose migrations under `backend/migrations/`, which the backend
applies automatically on startup — see
[docs/architecture.md](docs/architecture.md#database-schema-and-migrations).

### 2. Backend

```bash
cd backend
cp ../.env.example .env   # adjust DB_* values for your local Postgres
go mod download
go run .
```

The server reads configuration from environment variables (see
[`.env.example`](.env.example)); a local `.env` file is loaded automatically.
It listens on `PORT` (default `8080`).

### 3. Frontend

```bash
cd frontend
npm install
npm run dev
```

Vite proxies requests beginning with `/api` to the backend and strips the prefix
(see [`frontend/vite.config.ts`](frontend/vite.config.ts)), so no extra
configuration is needed in development. The backend registers its routes at the
root, not under `/api`.

## Configuration

All configuration is via environment variables, documented in
[`.env.example`](.env.example). Highlights:

| Variable | Purpose | Default |
| --- | --- | --- |
| `DB_HOST`/`DB_PORT`/`DB_USER`/`DB_PASSWORD`/`DB_NAME` | Postgres connection | — |
| `SSLMODE` | Postgres SSL mode | `disable` |
| `PORT` | Backend listen port | `8080` |
| `FRONTEND_URL` | Frontend origin (redirects + CORS) | `http://localhost:5173` |
| `SECURE_COOKIES` | Mark auth cookies `Secure` (use in production) | `false` |
| `SESSION_SECRET` | Key for signing the display cookies | ephemeral random (logins don't survive a restart) |
| `DISCORD_CLIENT_ID`/`DISCORD_CLIENT_SECRET`/`DISCORD_REDIRECT_URL` | Discord OAuth | — |

## Testing & linting

**Backend** (run from `backend/`):

```bash
go build ./...
go vet ./...
go test ./...     # handler + DAO tests (go-sqlmock, no live DB required)
gofmt -l .        # should print nothing
```

**Frontend** (run from `frontend/`):

```bash
npm run lint      # eslint
npx tsc -b        # type-check
npm run test      # vitest
npm run build     # production build
```

CI ([`.github/workflows/ci.yml`](.github/workflows/ci.yml)) runs all of the
above on every push and pull request to `main`, plus CodeQL.

## License

MIT
