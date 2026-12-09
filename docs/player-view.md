# Player view and hidden combatants

The DM sees the whole encounter. A **member** — a friend the encounter was
shared with (`encounter_users`) — sees a deliberately coarser view: the turn
order and *how hurt* an enemy looks, but not the numbers behind it.

Two rules produce that view, and both live on the **server**: redaction happens
before anything is serialised, so hidden stats never reach a player's browser.
The frontend mirrors the rules only so the DM can preview them locally.

## What a member receives

| Data | DM (owner) | Member (player) |
| --- | --- | --- |
| Character list | everything | hidden combatants removed entirely |
| NPC `ArmorClass`, `ToHitModifier` | real values | `0`, with `Redacted: true` |
| NPC `CurrentHP`, `MaxHP`, `TempHP` | real values | `0`; coarse `HealthStatus` instead |
| PC stats | unchanged | unchanged (the party can see each other's sheets) |
| Ledger entries for a hidden actor | kept | dropped |
| Ledger `hp_change` for NPC actors | real amount | `0`; the entry itself stays |
| Ledger `hp_change` for PC actors | real amount | unchanged |
| Round, turn order, active creature | real | real |

`HealthStatus` buckets HP the way a DM would describe it at the table:

| HP | `HealthStatus` |
| --- | --- |
| `current <= 0` | `Down` |
| `current * 2 <= max` (half or less) | `Bloodied` |
| `current < max` | `Wounded` |
| otherwise | `Healthy` |

The ledger amount is zeroed rather than removed so the log still reads
naturally ("Goblin 2 took damage"), exactly as `CombatLog` renders a zero
magnitude. Because a nudge only says "something changed", the zeroing can't be
back-solved from ordering either.

What a member can still *do* is separate from what they can *see*: they may
record reactions and death saves, edit their own PC, and advance the turn, but
not touch the roster, NPC stats, visibility or the combat flow. See the `Role`
column in [api.md](api.md).

## Hidden (staged) combatants

The DM can stage combatants that players must not know about yet — an ambush
waiting offstage.

- Hidden characters are filtered **out of the player list** (not redacted, so no
  row, no name, no initiative gap) and their ledger entries are dropped.
- They are skipped in turn order: the DAO's `loadTurnOrder` selects
  `... WHERE encounter_id = $1 AND NOT hidden`, so a staged creature never holds
  the turn.
- They appear in the DM's "staged" panel (`HiddenCombatants`) instead of the
  initiative list, and are excluded from the "has combatants" checks that gate
  Start/Next.
- Hiding the active creature clears the active flag, so the turn can't sit on
  someone nobody can see.

**Reveal** happens in three ways:

1. the DM clicks *Reveal* (`POST /encounters/combat/visibility` with
   `hidden: false`);
2. the DM schedules an arrival round when staging (`reveal_round: N`), and the
   creature joins automatically when that round begins — checked at `StartCombat`
   for round 1 and on each round wrap in `AdvanceTurn`;
3. revealing rolls initiative for the creature when it has none yet
   (`d20 + DEX` modifier, from the template for NPCs).

When any creature is revealed mid-fight the turn order is re-read, so a newcomer
with high initiative can act before the next creature would have.

## Where the rules live

| Piece | Location |
| --- | --- |
| Server redaction | [`backend/player_view.go`](../backend/player_view.go) — `healthStatus`, `redactNpcsForPlayers`, `dropHiddenForPlayers`, `redactLedgerForPlayers` |
| Applied in `GET /characters` | `apiCharactersHandler` (only for `roleMember`) |
| Applied in `GET /encounters/ledger` | `apiEncounterLedgerHandler` (only for `roleMember`) |
| Frontend mirror | [`frontend/src/lib/playerView.ts`](../frontend/src/lib/playerView.ts) — `healthStatus`, `redactForPlayers`, `redactLedgerForPlayers` |
| DM preview | `CharacterList`'s "Preview as player" toggle (`PlayerPreviewToggle`) |
| Tests | `backend/player_view_test.go`, `frontend/src/lib/playerView.test.ts` |

## Keeping the two mirrors in sync

Members never exercise the frontend mirror — their data arrives already
redacted — so `playerView.ts` exists purely for the DM's preview. That means a
drift between the two copies is invisible in normal play until a DM previews
during a fight.

Both test suites therefore use the **same fixtures and expectations**:
`TestHealthStatus` / `TestRedactNpcsForPlayers` / `TestDropHiddenForPlayers` /
`TestRedactLedgerForPlayers` on the Go side, and the matching `describe` blocks in
`playerView.test.ts`. When changing one side, change the other and update both
tests in the same commit.

A subtlety the preview must respect: the DM's own character list still contains
hidden combatants and the unredacted ledger, and `characterNameByID` resolves
names from that full list. Names aren't secret, so that is intentional — the
redacted list is only for *rendering* rows.
