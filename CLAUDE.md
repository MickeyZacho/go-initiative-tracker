# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

A web-based TTRPG initiative tracker. A Go (`net/http`) backend exposes a JSON API
over PostgreSQL; a React 19 + Material UI frontend (Vite) consumes it. Optional
Discord OAuth2 scopes characters/encounters to the signed-in user.

## Commands

Run backend commands from `backend/`, frontend commands from `frontend/`.

**Backend (Go 1.25):**
```bash
go build ./...            # build
go vet ./...              # vet
gofmt -l .                # list unformatted files; CI fails if any (gofmt is required, not optional)
go test ./...             # run all tests
go test -run TestName ./  # run a single test
go run .                  # run server (needs DB_* env vars; loads ./.env if present)
```

**Frontend (Node 22):**
```bash
npm run dev     # Vite dev server on :5173
npm run lint    # eslint
npx tsc -b      # type-check
npm run test    # vitest
npm run build   # tsc -b && vite build
```

Node/npm/npx are on PATH in this environment's Bash (verified).

**Full dev stack (recommended):** `docker compose -f docker-compose.dev.yml up --build`
brings up Postgres (seeded from `start.sql`), the backend with `air` hot reload, and
the Vite dev server. CI (`.github/workflows/ci.yml`) runs the backend and frontend
command sets above on every push/PR to `main`.

## Architecture

**Request path & the `/api` rewrite.** The backend registers routes at the *root*
(`/characters`, `/encounters`, `/npcs/templates`, …) — there is no `/api` prefix on
the server. The frontend calls everything under `/api/...`, and the Vite proxy
(`vite.config.ts`) strips `/api` before forwarding to the backend. So a frontend
`/api/characters` hits the backend's `/characters`. Keep this in mind when adding
routes: register at root in `backend/routes.go` (Go 1.22 method patterns), call
with `/api` from the frontend.

**Backend layering.** `backend/main.go` holds bootstrap and the CORS/body-cap/
panic middleware (`loggingMiddleware`); `backend/routes.go` holds the route table;
handlers live in topic files (`*_handlers.go`, `auth.go`). Data access is isolated in
`backend/dao/` — one file per table/concern, each exposing an **interface + impl +
`NewXxxDAO(db)` constructor**. Handlers are methods on `server`
(`backend/server.go`), which owns the DAO interfaces and the deployment `config`
(`backend/config.go`): `newServer(db, cfg)` is the only wiring point and
`newRouter(server)` registers the methods, so there is no package-level DAO or
configuration state. Combat ordering/turn logic lives in the DAO layer
(`encounter_character_dao.go`: `StartCombat`, `AdvanceTurn`, `ResetCombat` run inside
transactions, ordering by `initiative DESC, character_id ASC`).

**No server-side selection state.** The backend holds no "selected encounter":
every encounter-scoped endpoint takes `encounter_id` explicitly (body or query),
so concurrent users never see each other's selection. Keep it that way — don't
reintroduce package-level mutable state for per-user context. Handlers live in
topic files (`characters_handlers.go`, `combat_handlers.go`, …); `main.go` is
bootstrap + routing. Access checks go through `requireEncounterOwner` /
`requireEncounterAccess` in `authz.go`.

**Auth model.** Discord OAuth2 (`/login/discord` → `/auth/discord/callback`) sets
HttpOnly cookies `discord_user`, `discord_id`, `discord_avatar` — there is no JWT or
session store. Ownership is enforced by matching the `discord_id` cookie against a
row's `owner_id` (see `*ByOwner` DAO methods and `getDiscordIDFromRequest`). When
logged out, list endpoints fall back to returning all rows. `secureCookies` is gated
by `SECURE_COOKIES=true`.

**Frontend.** `App.tsx` routes with `react-router-dom` (`/characters`,
`/encounters`, `/combat/:encounterId`, `/npcs`, `/friends`). Components in `src/components/`,
data-fetching in `src/hooks/` (`useCharacters`, `useEncounters`, `useCombatLog`,
`useNpcTemplates`; the combat screen is split into `useCombatSetup` (data + SSE)
and `useCombatActions` (mutations)). All network calls go through `src/lib/http.ts`
(`apiGet`/`apiGetArray`/`apiPost`), which sends `credentials: "include"` (for the
Discord cookie) and enforces the `{ status: "success", message? }` envelope that
mutation endpoints return. Uses the React Compiler (babel plugin) — avoid manual
`useMemo`/`useCallback` micro-optimizations that fight it.

**Database.** Schema + seed data in `start.sql` (tables: `users`, `npc_templates`,
`characters`, `encounters`, `encounter_ledger`, `encounter_characters`,
`encounter_users`, `encounter_character_conditions`; `friendships` and later
columns come from the migrations). Postgres containers auto-load it via
`/docker-entrypoint-initdb.d`; for manual setup, `psql -f start.sql`.

**Migrations.** `start.sql` is the baseline that seeds a *fresh* database only
(initdb runs it just once, on an empty data dir). Every schema change *after* the
baseline is an additive, versioned migration under `backend/migrations/*.sql`
(goose format: `NNNNN_name.sql` with `-- +goose Up`/`Down` sections). These are
embedded into the binary (`migrations.go`) and applied automatically at startup
by `runMigrations` after the DB is reachable, so fresh and long-lived databases
converge instead of drifting. **Do not hand-patch a running DB's schema** — add a
migration. Write them defensively (`ADD COLUMN IF NOT EXISTS`) so they no-op on
databases that already have the change. goose tracks applied versions in
`goose_db_version`.

Deeper references live in `docs/`: `architecture.md` (request path, layering,
SSE, migrations, testing), `api.md` (endpoint/status reference) and
`player-view.md` (member redaction + hidden combatants). Keep those in sync when
behaviour changes; keep this file as the concise agent guide.

## Testing

Backend tests use `httptest` for handlers and **go-sqlmock** for the DAO layer (no
real DB). There is no global DAO or configuration state: each handler test builds
its own `*server` over a fresh sqlmock with `newFullMock` (all DAOs on one
connection, so ordered expectations line up) or `newTestServer` (handlers that
reject before any query), then calls `srv.someHandler(rr, req)`. Deployment config
lives on the server (`server.cfg`, see `backend/config.go`); tests that need a
different frontend URL, CORS list, OAuth client, cookie secret or build version
copy `testConfig`, change that field and use `newTestServerWithConfig`. Handler
tests (and almost all DAO tests) opt into `t.Parallel()`; only the DAO tests that
swap the `RollD20` / `pickIndex` seams stay sequential.
Frontend unit tests use vitest (`npm test`); the frontend CI gate is lint +
`tsc -b` + `npm run test` + build.

## Configuration

All config is environment variables (documented in `.env.example`; `backend/main.go`
loads a local `.env` automatically, env vars take precedence). Key ones: `DB_HOST`,
`DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME`, `SSLMODE` (default `disable`), `PORT`
(default `8080`), `FRONTEND_URL`, `SECURE_COOKIES`, and `DISCORD_CLIENT_ID` /
`DISCORD_CLIENT_SECRET` / `DISCORD_REDIRECT_URL` for OAuth.
