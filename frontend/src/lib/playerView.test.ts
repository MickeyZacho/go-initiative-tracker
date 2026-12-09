import { describe, expect, it } from "vitest";
import type { Character } from "../components/CharacterList";
import type { LedgerEntry } from "../hooks/useCombatLog";
import {
	healthStatus,
	redactForPlayers,
	redactLedgerForPlayers,
} from "./playerView";

const base: Character = {
	ID: 1,
	Name: "x",
	ArmorClass: 15,
	ToHitModifier: 4,
	MaxHP: 10,
	CurrentHP: 10,
	Initiative: 12,
	IsActive: false,
	OwnerID: "dm",
	Type: "npc",
	ReactionUsed: false,
};

describe("healthStatus", () => {
	it("buckets HP like the backend", () => {
		expect(healthStatus(10, 10)).toBe("Healthy");
		expect(healthStatus(9, 10)).toBe("Wounded");
		expect(healthStatus(6, 10)).toBe("Wounded");
		// Bloodied starts exactly at half, matching backend/player_view_test.go.
		expect(healthStatus(5, 10)).toBe("Bloodied");
		expect(healthStatus(4, 10)).toBe("Bloodied");
		expect(healthStatus(1, 10)).toBe("Bloodied");
		expect(healthStatus(0, 10)).toBe("Down");
		expect(healthStatus(-3, 10)).toBe("Down");
		// A max of 0 (unknown) always reads as Healthy, same as the backend.
		expect(healthStatus(4, 0)).toBe("Healthy");
	});
});

describe("redactForPlayers", () => {
	it("hides NPC numbers and keeps PCs", () => {
		const [npc, pc] = redactForPlayers([
			{ ...base, CurrentHP: 4 },
			{ ...base, ID: 2, Type: "pc" },
		]);
		expect(npc).toMatchObject({
			Redacted: true,
			HealthStatus: "Bloodied",
			ArmorClass: 0,
			CurrentHP: 0,
			MaxHP: 0,
			ToHitModifier: 0,
			Initiative: 12,
		});
		expect(pc.Redacted).toBeUndefined();
		expect(pc.ArmorClass).toBe(15);
	});

	it("drops hidden combatants entirely", () => {
		const out = redactForPlayers([
			base,
			{ ...base, ID: 2, Hidden: true, RevealRound: 3 },
			{ ...base, ID: 3, Type: "pc", Hidden: true },
		]);
		expect(out.map((c) => c.ID)).toEqual([1]);
	});
});

// Same fixture as backend/player_view_test.go's TestRedactLedgerForPlayers: the
// two mirrors must agree on what a shared member sees.
const ledgerEntry = (over: Partial<LedgerEntry>): LedgerEntry => ({
	id: 1,
	encounter_id: 1,
	actor_id: 1,
	actor_name: "x",
	actor_type: "pc",
	actor_hidden: false,
	target_id: null,
	target_name: null,
	action_type: "damage",
	hp_change: -5,
	description: "",
	created_at: "2024-01-01T00:00:00Z",
	...over,
});

describe("redactLedgerForPlayers", () => {
	it("drops hidden actors and zeroes NPC amounts, keeping PCs", () => {
		const out = redactLedgerForPlayers([
			ledgerEntry({
				id: 1,
				actor_name: "Aria",
				action_type: "damage",
				hp_change: -7,
			}),
			ledgerEntry({
				id: 2,
				actor_name: "Goblin 1",
				actor_type: "npc",
				action_type: "damage",
				hp_change: -5,
			}),
			ledgerEntry({
				id: 3,
				actor_name: "Goblin 1",
				actor_type: "npc",
				action_type: "heal",
				hp_change: 3,
			}),
			ledgerEntry({
				id: 4,
				actor_name: "Ambush Drake",
				actor_type: "npc",
				hp_change: -9,
				actor_hidden: true,
			}),
			ledgerEntry({
				id: 5,
				actor_name: "Aria",
				action_type: "condition",
				hp_change: 0,
				description: "prone",
			}),
		]);

		expect(out.map((e) => e.id)).toEqual([1, 2, 3, 5]);
		expect(out[0].hp_change).toBe(-7); // PC damage stays visible
		expect(out[1]).toMatchObject({ hp_change: 0, action_type: "damage" });
		expect(out[2]).toMatchObject({ hp_change: 0, action_type: "heal" });
		expect(out[3].description).toBe("prone");
	});

	it("does not mutate the input entries", () => {
		const input = [
			ledgerEntry({ actor_type: "npc", hp_change: -5 }),
		];
		redactLedgerForPlayers(input);
		expect(input[0].hp_change).toBe(-5);
	});
});
