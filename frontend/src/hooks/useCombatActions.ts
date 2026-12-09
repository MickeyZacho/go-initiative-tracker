import { useCallback, type Dispatch, type SetStateAction } from "react";
import { apiPost } from "../lib/http";
import type { Character } from "../components/CharacterList";
import type { NpcTemplate } from "./useNpcTemplates";
import type { CustomCharacterDraft } from "../components/AddCustomCharacterControl";

// Everything the combat mutations need from the screen that owns the data.
export interface CombatActionDeps {
	encounterId: number;
	// Number of combatants in the encounter (including staged ones); used to
	// skip "next turn" when the fight is empty.
	characterCount: number;
	combatBusy: boolean;
	setCombatBusy: (busy: boolean) => void;
	setCharacters: Dispatch<SetStateAction<Character[]>>;
	setActionError: (message: string) => void;
	fetchCharacters: (encounterId: number) => Promise<void>;
	fetchLedger: (encounterId: number) => Promise<void>;
	fetchCombatState: (encounterId: number) => Promise<void>;
	// Re-pulls the DM's character library after a custom character is created.
	fetchLibraryCharacters: () => Promise<void>;
	// Staging applied to whatever is added next (hidden, optional arrival round).
	staging: () => { hidden: boolean; reveal_round: number | null };
	selectedAddNpc: NpcTemplate | null;
	selectedAddCharacterId: number;
}

// useCombatActions is the mutation cluster for one encounter: every call posts
// to the backend and then re-pulls the data this viewer displays. Nothing here
// holds selection state — the encounter id is an explicit argument everywhere.
export function useCombatActions({
	encounterId,
	characterCount,
	combatBusy,
	setCombatBusy,
	setCharacters,
	setActionError,
	fetchCharacters,
	fetchLedger,
	fetchCombatState,
	fetchLibraryCharacters,
	staging,
	selectedAddNpc,
	selectedAddCharacterId,
}: CombatActionDeps) {
	const saveCharacter = useCallback(
		async (character: Character) => {
			const idToSend = character.ID > 2147483647 ? 0 : character.ID;
			await apiPost(
				"/save-character",
				{
					id: idToSend,
					name: character.Name,
					armorClass: Number(character.ArmorClass),
					maxHP: Number(character.MaxHP),
					currentHP: Number(character.CurrentHP),
					tempHP: Number(character.TempHP ?? 0),
					initiative: Number(character.Initiative),
					toHitModifier: Number(character.ToHitModifier ?? 0),
					isActive: Boolean(character.IsActive),
					type: character.Type,
					encounter_id: encounterId,
				},
				"Failed to save character",
			);
			await fetchCharacters(encounterId);
		},
		[encounterId, fetchCharacters],
	);

	// Hand the turn to a specific character (the row's "give turn" button), so
	// the server's turn pointer moves and a subsequent "next turn" continues from
	// there. The row updates IsActive locally for instant feedback; this syncs
	// the server and re-pulls on failure.
	const setActiveCharacter = useCallback(
		async (characterID: number) => {
			if (!encounterId || !characterID) return;
			try {
				await apiPost(
					"/encounters/combat/set-active",
					{
						encounter_id: encounterId,
						character_id: characterID,
					},
					"Failed to give turn",
				);
			} catch (err) {
				setActionError(
					err instanceof Error ? err.message : "Failed to give turn",
				);
				await fetchCharacters(encounterId);
			}
		},
		[encounterId, fetchCharacters, setActionError],
	);

	const addCondition = useCallback(
		async (
			characterID: number,
			condition: string,
			durationRounds: number | null,
			level: number | null,
			note = "",
		) => {
			if (!encounterId || !characterID || !condition) return;
			setActionError("");
			try {
				await apiPost(
					"/encounters/conditions/add",
					{
						encounter_id: encounterId,
						character_id: characterID,
						condition,
						duration_rounds: durationRounds,
						level,
						note,
					},
					"Failed to add condition",
				);
				await fetchCharacters(encounterId);
			} catch (err) {
				setActionError(
					err instanceof Error ? err.message : "Failed to add condition",
				);
			}
		},
		[encounterId, fetchCharacters, setActionError],
	);

	const removeCondition = useCallback(
		async (conditionID: number) => {
			if (!encounterId || !conditionID) return;
			setActionError("");
			try {
				await apiPost(
					"/encounters/conditions/remove",
					{
						encounter_id: encounterId,
						condition_id: conditionID,
					},
					"Failed to remove condition",
				);
				await fetchCharacters(encounterId);
			} catch (err) {
				setActionError(
					err instanceof Error ? err.message : "Failed to remove condition",
				);
			}
		},
		[encounterId, fetchCharacters, setActionError],
	);

	// Toggle a character's reaction between spent and available. We flip it locally
	// first for instant feedback, then persist; the live-sync refetch (and the
	// automatic reset on a character's turn) keep every viewer in step.
	const setReaction = useCallback(
		async (characterID: number, used: boolean) => {
			if (!encounterId || !characterID) return;
			setCharacters((prev) =>
				prev.map((c) =>
					c.ID === characterID ? { ...c, ReactionUsed: used } : c,
				),
			);
			try {
				await apiPost(
					"/encounters/combat/reaction",
					{
						encounter_id: encounterId,
						character_id: characterID,
						reaction_used: used,
					},
					"Failed to update reaction",
				);
			} catch (err) {
				setActionError(
					err instanceof Error ? err.message : "Failed to update reaction",
				);
				await fetchCharacters(encounterId);
			}
		},
		[encounterId, setCharacters, fetchCharacters, setActionError],
	);

	// Record a downed PC's death saves. Optimistic, like the reaction toggle;
	// re-pull on failure.
	const setDeathSaves = useCallback(
		async (characterID: number, successes: number, failures: number) => {
			if (!encounterId || !characterID) return;
			setCharacters((prev) =>
				prev.map((c) =>
					c.ID === characterID
						? { ...c, DeathSaveSuccesses: successes, DeathSaveFailures: failures }
						: c,
				),
			);
			try {
				await apiPost(
					"/encounters/combat/death-saves",
					{
						encounter_id: encounterId,
						character_id: characterID,
						successes,
						failures,
					},
					"Failed to update death saves",
				);
			} catch (err) {
				setActionError(
					err instanceof Error ? err.message : "Failed to update death saves",
				);
				await fetchCharacters(encounterId);
			}
		},
		[encounterId, setCharacters, fetchCharacters, setActionError],
	);

	// Removing drops the creature's HP, initiative and conditions for this
	// encounter, and the trash icon sits among the other row controls, so ask
	// first — the other pages already confirm their deletes.
	const removeCharacter = async (character: Character) => {
		const name = character.Name || "this character";
		if (!window.confirm(`Remove ${name} from the encounter?`)) {
			return;
		}
		setActionError("");
		try {
			await apiPost(
				"/remove-character-from-encounter",
				{
					encounter_id: encounterId,
					character_id: character.ID,
				},
				"Failed to remove character",
			);
			await fetchCharacters(encounterId);
		} catch (err) {
			setActionError(
				err instanceof Error ? err.message : "Failed to remove character",
			);
		}
	};

	// Hide a combatant (optionally scheduling its arrival round) or reveal it
	// now. Revealing rolls initiative server-side if none was set.
	const setVisibility = async (
		character: Character,
		hidden: boolean,
		revealRound: number | null = null,
	) => {
		if (!encounterId) return;
		setActionError("");
		try {
			await apiPost(
				"/encounters/combat/visibility",
				{
					encounter_id: encounterId,
					character_id: character.ID,
					hidden,
					reveal_round: revealRound,
				},
				hidden ? "Failed to hide combatant" : "Failed to reveal combatant",
			);
			await fetchCharacters(encounterId);
		} catch (err) {
			setActionError(
				err instanceof Error ? err.message : "Failed to update visibility",
			);
		}
	};

	const addExistingCharacterToEncounter = async () => {
		if (!encounterId || !selectedAddCharacterId) {
			return;
		}
		try {
			await apiPost(
				"/add-character-to-encounter",
				{
					encounter_id: encounterId,
					character_id: selectedAddCharacterId,
					...staging(),
				},
				"Failed to add character to encounter",
			);
			await fetchCharacters(encounterId);
		} catch (err) {
			setActionError(
				err instanceof Error ? err.message : "Failed to add character",
			);
		}
	};

	// Create a brand-new character/NPC and drop it straight into the encounter.
	// /save-character with id=0 + encounter_id both persists it and adds it, so we
	// also refresh the library list to pick up the newly created character.
	const addCustomCharacterToEncounter = async (draft: CustomCharacterDraft) => {
		if (!encounterId) {
			return;
		}
		setActionError("");
		try {
			await apiPost(
				"/save-character",
				{
					id: 0,
					name: draft.name,
					armorClass: draft.armorClass,
					maxHP: draft.maxHP,
					currentHP: draft.maxHP,
					initiative: draft.initiative,
					toHitModifier: draft.toHitModifier,
					isActive: false,
					type: draft.type,
					encounter_id: encounterId,
					...staging(),
				},
				"Failed to add custom character",
			);
			await fetchCharacters(encounterId);
			await fetchLibraryCharacters();
		} catch (err) {
			setActionError(
				err instanceof Error
					? err.message
					: "Failed to add custom character",
			);
		}
	};

	// Add one or more copies of an NPC template to the encounter. The backend
	// numbers them (optionally nicknames them) and rolls their initiative.
	const addNpcToEncounter = async (count: number, generateNames: boolean) => {
		if (!encounterId || !selectedAddNpc) {
			return;
		}
		setActionError("");
		try {
			await apiPost(
				"/npcs/templates/create-character",
				{
					encounter_id: encounterId,
					npc_template_id: selectedAddNpc.ID,
					count,
					generate_names: generateNames,
					...staging(),
				},
				"Failed to add NPC to encounter",
			);
			await fetchCharacters(encounterId);
		} catch (err) {
			setActionError(
				err instanceof Error ? err.message : "Failed to add NPC",
			);
		}
	};

	// Run one combat-control call (start / next / end), then refresh the rows,
	// round and log. combatBusy guards against double-advancing on a fast
	// double-click or held spacebar.
	const runCombatAction = useCallback(
		async (path: string, failure: string) => {
			if (!encounterId || combatBusy) return;
			setActionError("");
			setCombatBusy(true);
			try {
				await apiPost(path, { encounter_id: encounterId }, failure);
				await Promise.all([
					fetchCharacters(encounterId),
					fetchCombatState(encounterId),
					fetchLedger(encounterId),
				]);
			} catch (err) {
				setActionError(err instanceof Error ? err.message : failure);
			} finally {
				setCombatBusy(false);
			}
		},
		[
			encounterId,
			combatBusy,
			fetchCharacters,
			fetchCombatState,
			fetchLedger,
			setCombatBusy,
			setActionError,
		],
	);

	const nextCharacter = useCallback(() => {
		if (characterCount === 0) return;
		void runCombatAction("/encounters/combat/next-turn", "Failed to advance turn");
	}, [characterCount, runCombatAction]);

	const startCombat = () =>
		void runCombatAction("/encounters/combat/start", "Failed to start combat");

	const endCombat = () => {
		if (
			!window.confirm(
				"End combat? This clears whose turn it is and resets the round counter. HP and conditions are kept.",
			)
		) {
			return;
		}
		void runCombatAction("/encounters/combat/setup", "Failed to end combat");
	};

	const rollNpcInitiative = () =>
		void runCombatAction(
			"/encounters/combat/roll-npc-initiative",
			"Failed to roll initiative",
		);

	return {
		saveCharacter,
		setActiveCharacter,
		addCondition,
		removeCondition,
		setReaction,
		setDeathSaves,
		removeCharacter,
		setVisibility,
		addExistingCharacterToEncounter,
		addCustomCharacterToEncounter,
		addNpcToEncounter,
		runCombatAction,
		nextCharacter,
		startCombat,
		endCombat,
		rollNpcInitiative,
	};
}
