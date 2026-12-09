# Architecture

A single-page React app talks to a Go `net/http` server over a JSON API, backed
by PostgreSQL. Discord OAuth2 (optional) scopes characters, encounters and
templates to the signed-in user.

```
browser ──► /api/*  ──► proxy (Vite dev | Caddy prod) ──► Go server (root routes) ──► PostgreSQL
```

- [Request path and the `/api` rewrite](#request-path-and-the-api-rewrite)
- [Backend layering](#backend-layering)
- [No server-side selection state](#no-server-side-selection-state)
- [Auth and roles](#auth-and-roles)
- [Realtime: the SSE nudge stream](#realtime-the-sse-nudge-stream)
- [DAO sentinel errors](#dao-sentinel-errors)
- [Database schema and migrations](#database-schema-and-migrations)
- [Frontend structure](#frontend-structure)
- [Testing](#testing)
- [Deployment](#deployment)

## Request path and the `/api` rewrite

The backend registers its routes at the **root** — `/characters`,
`/encounters/combat/next-turn`, `/login/discord`. There is no `/api` prefix on
the server (see [`backend/routes.go`](../backend/routes.go)).

The frontend calls everything under `/api/...`. Both proxies strip the prefix
before forwarding:

- dev: [`frontend/vite.config.ts`](../frontend/vite.config.ts)
  (`rewrite: (path) => path.replace(/^\/api/, "")`, target `backend:8080`);
- prod: [`caddy/Caddyfile`](../caddy/Caddyfile) (`handle_path /api/*`).

So a frontend call to `/api/characters` reaches the backend as `/characters`.

Routes use Go 1.22 **method patterns** (`"POST /encounters/combat/next-turn"`),
so the mux answers a wrong verb with `405 Method Not Allowed` and handlers never
inspect `r.Method` themselves. The one exception is `/user/theme`, which reads on
`GET` and saves on `POST`, so it has no method in its pattern.

CORS, the request-body cap (`maxRequestBodyBytes`) and panic recovery are applied
once to the whole mux in `loggingMiddleware` — not per route, because method
patterns do not match an `OPTIONS` preflight.

## Backend layering

| File(s) | Responsibility |
| --- | --- |
| `main.go` | Bootstrap: load `.env`, connect, run migrations, start the server |
| `server.go` | The `server` value holding every DAO interface plus the `config`; `newServer(db, cfg)` is the only wiring point |
| `config.go` | `config` (frontend URL, CORS allow-list, Discord OAuth client, cookie secret, build version), `configFromEnv`, origin checks |
| `routes.go` | The route table (method patterns → handler funcs) |
| `authz.go` | `requireEncounterOwner`, `requireEncounterAccess`, `resolveEncounterRole`, `writeJSONError` |
| `session.go`, `auth.go` | Cookies, Discord OAuth2 login/callback, `/me`, `/logout` |
| `events.go` | In-memory pub/sub + the SSE endpoint |
| `*_handlers.go` | One file per topic: `characters`, `encounters`, `combat`, `conditions`, `npc`, `friends`, `theme` |
| `player_view.go` | Server-side redaction for shared-encounter members |
| `combat_log.go` | Writes ledger rows as combat happens |
| `migrations.go` | Embedded goose migrations, applied at startup |
| `dao/` | One file per table/concern: **interface + impl + `NewXxxDAO(db)`** |

Handlers are **methods on `server`** (`server.go`) and talk only to its DAO
**interfaces**, never to `*sql.DB`. `newServer(db, cfg)` maps *one* database and
one `config` onto the server value, `newRouter(server)` registers the handler
methods and its middleware, and nothing handler-scoped lives in a package
global. That is what lets each test build its own server (and its own
configuration) over a `go-sqlmock` connection.

Anything that must be atomic — starting combat, advancing a turn, resetting
combat — lives in the DAO layer inside a transaction
(`dao/encounter_character_dao.go`: `StartCombat`, `AdvanceTurn`, `ResetCombat`),
not in a handler.

## No server-side selection state

The backend holds **no** "currently selected encounter". Every encounter-scoped
endpoint takes `encounter_id` explicitly, in the body or the query string, and
access is checked per request. Concurrent users therefore never see each other's
selection, and there is no per-user mutable state to make handlers stateful.

When adding an endpoint, keep it that way: pass the encounter id in, never store
it.

## Auth and roles

Discord OAuth2 (`GET /login/discord` → `GET /auth/discord/callback`) sets
signed, HttpOnly cookies: `discord_user`, `discord_id`, `discord_avatar`. There
is no JWT and no server-side session store — `getDiscordIDFromRequest` reads the
cookie, and `verifiedCookie` rejects a forged name/avatar; both are methods on
`server` and use the cookie secret from `server.cfg`. `session.go` owns the
signing/verification; `SECURE_COOKIES=true` marks the cookies `Secure` in
production, and the login flow keeps `state` in a short-lived cookie to defeat
CSRF.

Ownership is a string comparison between the `discord_id` cookie and a row's
`owner_id`. Three relationships matter (`authz.go`):

| Role | How it is derived | Can do |
| --- | --- | --- |
| **owner** (DM) | `encounters.owner_id == discord_id` | Everything in the encounter: roster, turn order, NPC stats, sharing |
| **member** (player) | row in `encounter_users` | Act on their own turn, edit PCs, see the **player view** (redacted stats, no hidden combatants) |
| **none** | logged out, or not shared | Nothing encounter-scoped (404/403) |

Logged-out visitors are deliberately lenient: list endpoints return public data
instead of `401` — `GET /characters` (no `encounter_id`) yields the seeded sample
characters and `GET /encounters` yields the owner-less encounters, so the app is
browsable before signing in. Writes still require a login.

## Realtime: the SSE nudge stream

`GET /encounters/events?encounter_id=N` is a `text/event-stream` that carries
**nudges**, not state: `data: combat` or `data: character`. Mutations publish a
nudge; every connected client re-fetches characters, ledger and round. That
keeps the wire format trivial and the ordering rules in one place (the server).

- `eventHub` (`events.go`) is an in-memory pub/sub keyed by encounter id.
  `publish` is a non-blocking send into each subscriber's small buffered
  channel, so a stuck client can never block a mutation handler.
- Every nudge carries an `id:` (a monotonic per-encounter counter) and the hub
  keeps the last 32 per encounter. A reconnecting client sends `Last-Event-ID`
  (the `EventSource` default) or `?last_event_id=` if it cannot set headers, and
  the handler replays everything newer before streaming live; a client that fell
  further behind than the retained window gets the single newest nudge once,
  which is enough because nudges are idempotent. The stream opens with
  `retry: 2000` so reconnects happen on a predictable ~2 s cadence.
- The stream is long-lived: the handler clears the server's write deadline via
  `http.ResponseController` and sends a `: ping` comment every 25 s to stay
  under Cloudflare's ~100 s idle timeout. It also sets `X-Accel-Buffering: no`
  so buffering proxies forward frames immediately.
- Caddy routes `/api/encounters/events*` with `flush_interval -1` so the proxy
  flushes each write instead of buffering it.
- Access matches the characters endpoint: a logged-in caller must own or be a
  member of the encounter; logged-out callers keep the lenient read path.
- Client side, [`useEncounterEvents`](../frontend/src/hooks/useEncounterEvents.ts)
  debounces `onmessage` **and** `onopen` into one refresh, so a mutation that
  happened while the tab was disconnected still reaches an up-to-date view on
  reconnect. `EventSource` auto-reconnects; the debounce keeps a reconnect storm
  from turning into a refetch storm.

**Single process only.** The hub is in memory, so this works because exactly one
backend instance runs. Running several replicas would need Postgres
`LISTEN/NOTIFY` (or similar) behind `publish`.

## DAO sentinel errors

The DAO layer reports "expected" failures with sentinel errors from
[`dao/errors.go`](../backend/dao/errors.go):

| Error | Meaning | Typical handler response |
| --- | --- | --- |
| `ErrNotFound` | No such row | `404` |
| `ErrDuplicate` | Unique constraint hit (friendship, name, member) | `409` |
| `ErrNotInEncounter` | Character is not part of that encounter | `404` |
| `ErrNoCombatants` | Encounter has no characters to act on | `400` |

Handlers branch with `errors.Is(err, dao.ErrX)` — never by matching error
strings. Wrap new errors with `fmt.Errorf("...: %w", dao.ErrNotFound)` so the
contract keeps working; a driver error that isn't wrapped is a `500`.

## Database schema and migrations

Tables created by `start.sql`: `users`, `npc_templates`, `characters`,
`encounters`, `encounter_ledger`, `encounter_characters`, `encounter_users`,
`encounter_character_conditions` — plus `friendships` and later columns/tables
added by the goose migrations.

**`start.sql` is the baseline for a *fresh* database only.** The Postgres
container runs it from `/docker-entrypoint-initdb.d` on an empty data directory;
it never runs again.

Every schema change *after* that baseline is an **additive, versioned goose
migration** in [`backend/migrations/`](../backend/migrations), named
`NNNNN_name.sql` with `-- +goose Up` / `-- +goose Down` sections. The files are
embedded into the binary (`migrations.go`) and applied automatically at startup
by `runMigrations` once the database is reachable, so fresh and long-lived
databases converge instead of drifting. goose records applied versions in
`goose_db_version`.

Rules of thumb:

- Write migrations defensively (`ADD COLUMN IF NOT EXISTS`, backfill before
  `SET NOT NULL`) so they no-op on databases that already have the change.
- **Never hand-patch a running database.** Add a migration.
- Never edit an already-applied migration; add a new one.

## Frontend structure

React 19 + Material UI, built by Vite, routed with `react-router-dom`
(`frontend/src/App.tsx`): `/characters`, `/encounters`, `/combat/:encounterId`,
`/npcs`, `/friends`.

| Directory | Contents |
| --- | --- |
| `src/components/` | Screens (`CharactersPage`, `EncountersPage`, `NpcsPage`, `FriendsPage`) and combat pieces (`CharacterList` → `InitiativeTable` → `CharacterRow`, `CombatBar`, `CombatLog`, `HiddenCombatants`) |
| `src/hooks/` | Data fetching and screen logic: `useCharacters`, `useEncounters`, `useCombatLog`, `useCombatState`, `useEncounterEvents`, `useCombatSetup`, `useCombatActions`, … |
| `src/lib/` | Pure helpers with unit tests: `http`, `hp`, `concentration`, `playerView`, `characterDisplay` |

All network calls go through [`src/lib/http.ts`](../frontend/src/lib/http.ts)
(`apiGet` / `apiGetArray` / `apiPost`). It sends `credentials: "include"` (for
the Discord cookies) and enforces the mutation envelope
`{ "status": "success" | "error", "message"?: string }`.

`CharacterList` is lazy-loaded from `App.tsx`, so new combat modules should be
imported **statically** from it (as `InitiativeTable`, `CombatSidebar` and the
hooks are) to stay in the same chunk rather than spawning extra lazy boundaries.

The React Compiler (Babel plugin) is enabled, so components are memoised
automatically: don't add `useMemo`/`useCallback` micro-optimisations, and prefer
plain functions and small extracted components for readability.

Theme preference persists per user: the palette is stored as a JSON blob on the
`users` row and round-trips through `GET`/`POST /user/theme`
(see [`theme_handlers.go`](../backend/theme_handlers.go) and
`ThemeTokensProvider` on the client).

## Testing

**Backend.** Handler tests use `net/http/httptest`; DAO tests use
`github.com/DATA-DOG/go-sqlmock` (no live database). Handler tests build their own
`*server` over a fresh mock connection — `newFullMock(t)` returns `(mock,
*server)` with all DAOs sharing that connection, so ordered expectations that span
several DAOs (an access check, then a write) line up; `newTestServer(t)` does the
same for handlers that reject before querying. Deployment config rides on the
server too (`server.cfg`, see `config.go`), so a test that needs a different
frontend URL, origin allow-list, OAuth client, cookie secret or build version
copies `testConfig`, changes that one field and passes it to
`newFullMockWithConfig` / `newTestServerWithConfig`. There is no global DAO or
configuration state left, which is why handler tests (and almost every DAO test)
opt into `t.Parallel()`; the exceptions are the handful of DAO tests that swap
the package-level `RollD20` / `pickIndex` injection seams.

**Frontend.** `vitest` covers the pure helpers in `src/lib/` plus `npm run lint`
and `npx tsc -b`; there is no DOM testing setup, so component behaviour is
verified by type-check, build and manual smoke testing.

## Deployment

Production runs Postgres, the backend, the static frontend and Caddy (plus a
Cloudflare Tunnel) from `docker-compose.prod.yml`. See
[DEPLOY.md](../DEPLOY.md) for the full walkthrough — Cloudflare setup, secrets,
seeding, upgrades and the Raspberry Pi notes. This document deliberately does not
duplicate it.
