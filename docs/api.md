# API reference

The Go server registers every route at the **root** (`/characters`,
`/encounters/...`). The browser calls them under `/api/...`; Vite (dev) and
Caddy (prod) strip that prefix. Paths below are the **server** paths — prefix
them with `/api` from the frontend.

- [Conventions](#conventions)
- [Auth and session](#auth-and-session)
- [Characters](#characters)
- [Encounters](#encounters)
- [Combat](#combat)
- [Conditions](#conditions)
- [Combat log and live events](#combat-log-and-live-events)
- [Encounter members](#encounter-members)
- [NPC templates](#npc-templates)
- [Friends](#friends)
- [User settings and meta](#user-settings-and-meta)

## Conventions

**Roles.** `owner` = the DM who owns the encounter. `member` = a friend the
encounter was shared with (`encounter_users`). `any` = no encounter role needed.
"Login required" means a valid `discord_id` cookie.

**Envelopes.** Mutations return JSON:

```json
{ "status": "success", "message": "optional" }
```

plus endpoint-specific fields, e.g. `{ "status": "success", "character": {...} }`.
Errors always come back as:

```json
{ "status": "error", "message": "human readable" }
```

with a non-2xx status. Read endpoints (`GET /characters`, `GET /encounters`,
`GET /npcs/templates`, …) return bare JSON arrays/objects instead.

**Status codes you will see.**

| Code | When |
| --- | --- |
| `200` | OK |
| `400` | Malformed JSON, missing/invalid ids, failed validation (HP, counts, death saves, condition level) |
| `401` | Write attempted while logged out (`You must be signed in…`) |
| `403` | Valid login but wrong role/owner, or a resource owned by someone else |
| `404` | Unknown row, character not in the encounter, no pending friend request, unknown route |
| `405` | Wrong HTTP verb for the route (method patterns) |
| `409` | Duplicate: character already in the encounter, existing friend/pending request |
| `500` | Unexpected server/DB failure |

Bodies are capped (`maxRequestBodyBytes`); an oversized body surfaces as a decode
error → `400`.

**Time fields** are ISO-8601 strings (e.g. ledger `created_at`).

## Auth and session

| Method & path | Role | Notes |
| --- | --- | --- |
| `GET /login/discord` | any | Redirects to Discord; sets a short-lived `oauth_state` cookie (CSRF) |
| `GET /auth/discord/callback?code=&state=` | any | Validates `state`, exchanges the code, sets `discord_user` / `discord_id` / `discord_avatar` cookies, redirects to `FRONTEND_URL`. `400` bad/missing `code` or `state`; `500` token/user lookup failure |
| `POST /logout` | any | Clears the cookies → `{ "status": "success" }` |
| `GET /me` | any | `{ "loggedIn": bool, "username": string, "discordID": string, "avatar": string }` (empty strings when logged out) |

Cookies are HttpOnly and signed; `SECURE_COOKIES=true` marks them `Secure`.
There is no bearer token or session store — clients must send cookies
(`credentials: "include"`, which `src/lib/http.ts` already does).

## Characters

`Character` JSON shape (zero/absent fields omitted):

```json
{
  "ID": 1, "Name": "Aria", "ArmorClass": 17, "ToHitModifier": 6,
  "MaxHP": 30, "CurrentHP": 22, "TempHP": 4,
  "DeathSaveSuccesses": 0, "DeathSaveFailures": 0,
  "Initiative": 18, "IsActive": true, "OwnerID": "1234567890",
  "Type": "pc", "NpcTemplateID": null, "ReactionUsed": false,
  "Conditions": [ { "ID": 3, "Condition": "Prone", "DurationRounds": 2, "Level": null, "Note": "" } ],
  "Redacted": true, "HealthStatus": "Wounded",
  "Hidden": false, "RevealRound": null
}
```

`Conditions`, `TempHP`, death saves, `ReactionUsed`, `Hidden` and `RevealRound`
are encounter-scoped and only populated by the encounter queries. `Redacted` and
`HealthStatus` appear only in the [player view](player-view.md).

| Method & path | Role | Request | Success |
| --- | --- | --- | --- |
| `GET /characters?encounter_id=N` | owner/member (login) | — | `Character[]` |
| `GET /characters` | any | — | `Character[]`: the caller's own library, or the sample set when logged out |
| `GET /characters/library` | any | — | `Character[]`: the caller's reusable library (samples when logged out) |
| `POST /characters/library/save` | login required | `Character` (no encounter fields) | `{ "status": "success", "character": {...} }` |
| `POST /characters/library/delete` | login required | `{ "ID": 1 }` | `{ "status": "success" }` |
| `POST /save-character` | owner/member | `Character` + `encounter_id` (+ `hidden`, `reveal_round`) | `{ "status": "success", "character": {...} }` |
| `POST /add-character-to-encounter` | owner | `{ "character_id": 1, "encounter_id": 2, "hidden"?: bool, "reveal_round"?: int }` | `{ "status": "success" }` |
| `POST /remove-character-from-encounter` | owner | `{ "character_id": 1, "encounter_id": 2 }` | `{ "status": "success" }` |

Notes:

- `POST /save-character` with `id: 0` creates the character; with
  `encounter_id > 0` it also adds it to that encounter. `MaxHP` must be ≥ 1;
  `CurrentHP`/`TempHP` are clamped to ≥ 0 (and current ≤ max).
- Members may edit PCs but not NPCs (`403 Only the DM can edit NPCs`) and may
  not add creatures at all (`403 Only the DM can add creatures to this
  encounter`).
- An HP drop/rise writes a ledger entry automatically; granting temp HP is not
  healing and produces no entry. Saving into an encounter publishes a
  `character` nudge.
- Adding a character that is already in the encounter returns
  `409 Character is already in this encounter`.

## Encounters

| Method & path | Role | Request | Success |
| --- | --- | --- | --- |
| `GET /encounters` | any | — | `Encounter[]`: owned + shared; only owner-less encounters when logged out |
| `POST /encounters/save` | login required | `{ "Name": "Session 4" }` | `{ "status": "success", "encounter": {...} }` |
| `POST /encounters/delete` | owner | `{ "ID": 2 }` | `{ "status": "success" }` |

`Encounter` is `{ "ID": int, "Name": string, "OwnerID": string }`. The owner is
always the signed-in caller — an `OwnerID` in the body is ignored when unset and
never trusted otherwise. `400` for an empty name.

## Combat

All combat routes take `encounter_id` in the JSON body (except `GET …/state`,
which uses the query string). The roster and the flow of combat belong to the
**DM** (owner); members may end their own turn and record a reaction or death
saves, which is why those four carry the `owner/member` role.

| Method & path | Role | Request | Success |
| --- | --- | --- | --- |
| `POST /encounters/combat/start` | owner | `{ "encounter_id": 2 }` | `{ "status": "success", "active_character_id": 4 }` |
| `POST /encounters/combat/next-turn` | owner/member | `{ "encounter_id": 2 }` | `{ "status": "success", "active_character_id": 7 }` |
| `POST /encounters/combat/setup` | owner | `{ "encounter_id": 2 }` | `{ "status": "success" }` (ends combat: clears the active turn and round, keeps HP/conditions) |
| `POST /encounters/combat/set-active` | owner | `{ "encounter_id": 2, "character_id": 4 }` | `{ "status": "success", "active_character_id": 4 }` |
| `POST /encounters/combat/roll-npc-initiative` | owner | `{ "encounter_id": 2 }` | `{ "status": "success", "rolled": 3 }` |
| `POST /encounters/combat/reaction` | owner/member | `{ "encounter_id": 2, "character_id": 4, "reaction_used": true }` | `{ "status": "success", "reaction_used": true }` |
| `POST /encounters/combat/death-saves` | owner/member | `{ "encounter_id": 2, "character_id": 4, "successes": 1, "failures": 0 }` | `{ "status": "success" }` |
| `POST /encounters/combat/visibility` | owner | `{ "encounter_id": 2, "character_id": 9, "hidden": true, "reveal_round": 3 }` | `{ "status": "success", "hidden": true, "reveal_round": 3 }` |
| `GET /encounters/combat/state?encounter_id=2` | owner/member | — | `{ "status": "success", "round": 2 }` |

Turn order is `initiative DESC, character_id ASC`, computed and advanced in a
single transaction in the DAO. Downed and hidden combatants are skipped. `start`
and `next-turn` return `400 Encounter has no characters` when nobody is eligible.
`set-active` / `reaction` / `death-saves` return `404 Character not in
encounter` (or `ErrNotInEncounter`) for an id outside the encounter; death saves
must be in `0..3` (`400`). Every combat mutation publishes a `combat` nudge.

`visibility` stages a combatant (`hidden: true`, optional `reveal_round` ≥ 1) or
reveals it now; revealing rolls initiative server-side when none was set. A
non-hidden character id that isn't in the encounter yields `404`.

## Conditions

| Method & path | Role | Request | Success |
| --- | --- | --- | --- |
| `GET /encounters/conditions/catalog` | any | — | `ConditionInfo[]` (see below) |
| `POST /encounters/conditions/add` | owner/member | `{ "encounter_id": 2, "character_id": 4, "condition": "Prone", "duration_rounds": 2, "level": null, "note": "" }` | `{ "status": "success" }` |
| `POST /encounters/conditions/remove` | owner/member | `{ "encounter_id": 2, "condition_id": 3 }` | `{ "status": "success" }` |

`ConditionInfo` is `{ "Name": "Exhaustion", "MaxLevel": 6, "LevelEffects": ["…"] }`
— `MaxLevel` is `0` for binary conditions. Adding validates the name against the
catalog (`400 Unknown condition`), the duration (`400 Duration must be greater
than 0`), and the level (a level on a binary condition is a `400`, as is a value
outside `1..MaxLevel`). Re-adding a leveled condition upserts its level rather
than stacking. Removal of an unknown condition returns `404 Condition not
found`. Both mutations publish a `combat` nudge.

## Combat log and live events

| Method & path | Role | Notes |
| --- | --- | --- |
| `GET /encounters/ledger?encounter_id=2` | owner/member | `{ "status": "success", "entries": [...] }`, newest 50 |
| `GET /encounters/events?encounter_id=2` | owner/member (lenient when logged out) | `text/event-stream` of nudges |

Ledger entry:

```json
{
  "id": 41, "encounter_id": 2, "actor_id": 7, "actor_name": "Goblin 1",
  "actor_type": "npc", "target_id": 4, "target_name": "Aria",
  "action_type": "damage", "hp_change": -5,
  "description": "", "created_at": "2025-01-04T19:22:01Z"
}
```

`action_type` is one of `turn`, `damage`, `heal`, `condition`, `reaction`,
`stable`, `dead` (unknown/legacy rows fall back to `description`). Members get a
redacted ledger — see [player view](player-view.md).

The event stream carries idempotent nudges, not state:

```
retry: 2000

id: 17
data: combat

id: 18
data: character
```

with a `: ping` comment every 25 s. Every frame carries an `id`, so a client
that reconnects with `Last-Event-ID` (the `EventSource` default) or
`?last_event_id=N` is caught up on what it missed before live streaming resumes.
On any event (and on reconnect) the client re-fetches characters, ledger and
round; bursts are debounced. The stream is in-memory and single-process — see
[architecture#realtime](architecture.md#realtime-the-sse-nudge-stream).

## Encounter members

| Method & path | Role | Request | Success |
| --- | --- | --- | --- |
| `GET /encounters/members?encounter_id=2` | owner | — | `{ "status": "success", "members": [ {friend} ] }` |
| `POST /encounters/members/add` | owner | `{ "encounter_id": 2, "user_id": "1234567890" }` | `{ "status": "success" }` |
| `POST /encounters/members/remove` | owner | `{ "encounter_id": 2, "user_id": "1234567890" }` | `{ "status": "success" }` |

Sharing is friends-only: a non-friend target returns `403 You can only share
encounters with your friends`. Adding grants member (shared-edit) access, which
is what triggers the redacted player view for that user.

## NPC templates

| Method & path | Role | Request | Success |
| --- | --- | --- | --- |
| `GET /npcs/templates` | any | query: `q`, `type`, `size`, `min_cr`, `max_cr`, `source` (`custom`\|`srd`), `sort` (`name`\|`cr`), `limit`, `offset` | `NpcTemplate[]` (one page; app-made templates first) |
| `GET /npcs/templates/facets` | any | — | Facet counts for the filter UI |
| `POST /npcs/templates/save` | login required | `NpcTemplate` (`ID: 0` creates) | `{ "status": "success", "npc": {...} }` |
| `POST /npcs/templates/delete` | login required | `{ "ID": 5 }` | `{ "status": "success" }` |
| `POST /npcs/templates/create-character` | owner | `{ "npc_template_id": 5, "encounter_id": 2, "count": 2, "generate_names": true, "hidden": false, "reveal_round": null }` | `{ "status": "success", "characters": [...] }` |

Invalid `source`/`sort` values are `400`; an unowned template is `403`;
`create-character` requires a valid template (`404`), an encounter (`400 No
encounter selected`) and `1 ≤ count ≤ dao.MaxTemplateCopies` (`400`). It
publishes a `character` nudge.

## Friends

| Method & path | Role | Request | Success |
| --- | --- | --- | --- |
| `GET /friends` | login required | — | `{ "status": "success", "friends": [...] }` |
| `GET /friends/requests` | login required | — | `{ "status": "success", "incoming": [...], "outgoing": [...] }` |
| `POST /friends/request` | login required | `{ "username": "someone" }` | `{ "status": "success" }` |
| `POST /friends/accept` | login required | `{ "discord_id": "1234567890" }` | `{ "status": "success" }` |
| `POST /friends/decline` | login required | `{ "discord_id": "1234567890" }` | `{ "status": "success" }` |
| `POST /friends/remove` | login required | `{ "discord_id": "1234567890" }` | `{ "status": "success" }` |

`401` when logged out. Usernames are matched against users who have signed in at
least once (`404 No user with that username has signed in to this app`); you
cannot befriend yourself (`400`); an existing friendship or pending request is
`409`. `accept` with no pending request from that user is `404`. `decline` and
`remove` share a handler.

## User settings and meta

| Method & path | Role | Request | Success |
| --- | --- | --- | --- |
| `GET /user/theme` | any | — | `{ "loggedIn": bool, "theme": {...} \| null }` |
| `POST /user/theme` | login required | `{ "theme": { ...arbitrary JSON object... } }` | `{ "status": "success" }` |
| `GET /version` | any | — | `{ "version": "abc1234" }` |
| `GET /{$}` | any | — | Root index (redirect into the app) |

The theme is stored opaquely as JSON on the `users` row; the frontend validates
every field when applying it. `POST /user/theme` without a login is `401`, a
non-object payload is `400`, a missing user row is `404`, and any other verb is
`405`.
