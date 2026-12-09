import type { Character } from "../components/CharacterList";
import type { LedgerEntry } from "../hooks/useCombatLog";

// Mirrors the backend's player view (backend/player_view.go) so the DM can
// preview exactly what players see. Players never rely on this: their data
// arrives already redacted from the server.

export type HealthStatus = "Healthy" | "Wounded" | "Bloodied" | "Down";

export function healthStatus(current: number, max: number): HealthStatus {
	if (current <= 0) return "Down";
	if (max > 0 && current * 2 <= max) return "Bloodied";
	if (current < max) return "Wounded";
	return "Healthy";
}

export function redactForPlayers(characters: Character[]): Character[] {
	// Hidden (staged) combatants never reach players at all.
	return characters.filter((c) => !c.Hidden).map((c) =>
		c.Type !== "npc" || c.Redacted
			? c
			: {
					...c,
					Redacted: true,
					HealthStatus: healthStatus(c.CurrentHP, c.MaxHP),
					ArmorClass: 0,
					ToHitModifier: 0,
					CurrentHP: 0,
					MaxHP: 0,
					TempHP: 0,
				},
	);
}

// redactLedgerForPlayers mirrors the backend's ledger redaction: entries whose
// actor is a hidden (staged) combatant are dropped, and exact damage/healing on
// NPCs is zeroed so their HP can't be back-solved from the log. The entry itself
// stays ("Goblin 2 took damage") and PCs keep their numbers.
export function redactLedgerForPlayers(
	entries: LedgerEntry[],
): LedgerEntry[] {
	return entries
		.filter((entry) => !entry.actor_hidden)
		.map((entry) =>
			entry.actor_type === "npc" ? { ...entry, hp_change: 0 } : entry,
		);
}
