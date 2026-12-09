import { useState, useEffect, useCallback } from "react";
import ExpandMoreIcon from "@mui/icons-material/ExpandMore";
import VisibilityIcon from "@mui/icons-material/Visibility";
import VisibilityOutlinedIcon from "@mui/icons-material/VisibilityOutlined";
import { tint } from "../theme";
import { CharacterRow, ROW_COLUMNS, ROW_HEADERS } from "./CharacterRow";
import {
	Typography,
	Box,
	Select,
	MenuItem,
	FormControl,
	InputLabel,
	Stack,
	Accordion,
	AccordionSummary,
	AccordionDetails,
	Button,
	ButtonBase,
	Collapse,
	FormControlLabel,
	Switch,
	TextField,
	Paper,
	useMediaQuery,
	type Theme,
} from "@mui/material";
import { AddCharacterControl } from "./AddCharacterControl";
import { AddNpcControl } from "./AddNpcControl";
import {
	AddCustomCharacterControl,
	type CustomCharacterDraft,
} from "./AddCustomCharacterControl";
import { CombatLog } from "./CombatLog";
import { CombatBar } from "./CombatBar";
import { HiddenCombatants } from "./HiddenCombatants";
import type { SelectChangeEvent } from "@mui/material/Select";

import { useEncounters } from "../hooks/useEncounters";
import { useCharacters } from "../hooks/useCharacters";
import type { NpcTemplate } from "../hooks/useNpcTemplates";
import { useCombatLog } from "../hooks/useCombatLog";
import { useCombatState } from "../hooks/useCombatState";
import { useEncounterEvents } from "../hooks/useEncounterEvents";
import { apiGetArray, apiPost } from "../lib/http";
import { useMe } from "../hooks/useMe";
import { redactForPlayers, redactLedgerForPlayers } from "../lib/playerView";

export interface Condition {
	ID: number;
	EncounterID: number;
	CharacterID: number;
	Condition: string;
	DurationRounds: number | null;
	// Non-null only for leveled conditions (Exhaustion, 1-6).
	Level: number | null;
	Note: string;
}

// One catalog entry from the backend. MaxLevel is 0 for ordinary conditions and
// >0 for leveled ones (Exhaustion), which is what tells the picker to prompt for
// a level; LevelEffects describes each level, used as tooltip text.
export interface ConditionInfo {
	Name: string;
	MaxLevel: number;
	LevelEffects?: string[];
}

export interface Character {
	ID: number;
	Name: string;
	ArmorClass: number;
	ToHitModifier?: number;
	MaxHP: number;
	CurrentHP: number;
	// Per-encounter temporary HP; damage drains it before CurrentHP.
	TempHP?: number;
	// Death saving throws while a PC is at 0 HP (0-3 each).
	DeathSaveSuccesses?: number;
	DeathSaveFailures?: number;
	Initiative: number;
	IsActive: boolean;
	OwnerID: string;
	Type: string;
	// True once the character has spent its reaction this round; reset by the
	// backend when the character's turn begins.
	ReactionUsed: boolean;
	Conditions?: Condition[];
	// Player view: set on NPCs whose AC/HP/to-hit are hidden from players.
	Redacted?: boolean;
	HealthStatus?: string;
	// DM only: staged combatant, invisible to players and skipped in turn order
	// until revealed. RevealRound is the round it arrives automatically.
	Hidden?: boolean;
	RevealRound?: number | null;
}

// (Encounter and LedgerEntry interfaces removed; now provided by hooks or not needed)

interface CharacterListProps {
	initialEncounterId?: number | null;
}

export const CharacterList: React.FC<CharacterListProps> = ({
	initialEncounterId,
}) => {
	// Encounters
	const {
		encounters,
		encounterId,
		setEncounterId,
		fetchEncounters,
		error: encountersError,
		isLoading: encountersLoading,
	} = useEncounters(initialEncounterId);

	// Characters
	const {
		characters,
		setCharacters,
		fetchCharacters,
		isLoading: charactersLoading,
		error: charactersError,
	} = useCharacters();

	// NPC template picked in the (searchable) Add NPC control.
	const [selectedAddNpc, setSelectedAddNpc] = useState<NpcTemplate | null>(
		null,
	);

	// Combat Log
	const { ledgerEntries, fetchLedger } = useCombatLog();

	// Round counter
	const { round, fetchCombatState } = useCombatState();
	const [combatBusy, setCombatBusy] = useState(false);

	// Local state
	const [libraryCharacters, setLibraryCharacters] = useState<Character[]>([]);
	const [conditionCatalog, setConditionCatalog] = useState<ConditionInfo[]>([]);
	const [actionError, setActionError] = useState<string>("");
	const [selectedAddCharacterId, setSelectedAddCharacterId] =
		useState<number>(0);
	// Secondary combat surfaces are collapsed by default so the initiative list
	// stays the focus; users open them on demand.
	const [showAddControls, setShowAddControls] = useState<boolean>(false);
	// Staging applied to whatever is added next: hidden, optionally arriving
	// automatically at a given round.
	const [addHidden, setAddHidden] = useState(false);
	const [arrivalRound, setArrivalRound] = useState("");
	const staging = () => {
		if (!addHidden) return { hidden: false, reveal_round: null };
		const n = Math.floor(Number(arrivalRound));
		return {
			hidden: true,
			reveal_round: arrivalRound.trim() !== "" && n >= 1 ? n : null,
		};
	};

	// Compose error and loading states from hooks
	const isLoading = encountersLoading || charactersLoading;
	const composedError = encountersError || charactersError;
	// Fetch library characters and initialize on mount
	const fetchLibraryCharacters = useCallback(async () => {
		try {
			const data = await apiGetArray<Character>("/characters/library");
			setLibraryCharacters(data);
			if (data.length > 0) {
				setSelectedAddCharacterId(data[0].ID);
			}
		} catch {
			setLibraryCharacters([]);
		}
	}, []);

	// The condition catalog is a static, backend-owned list (the 5e set); fetch it
	// once so the row picker stays in sync with what the server will accept.
	useEffect(() => {
		void apiGetArray<ConditionInfo>("/encounters/conditions/catalog")
			.then(setConditionCatalog)
			.catch(() => setConditionCatalog([]));
	}, []);

	useEffect(() => {
		fetchEncounters(fetchCharacters, fetchLedger);
		fetchLibraryCharacters();
	}, [
		fetchEncounters,
		fetchCharacters,
		fetchLedger,
		fetchLibraryCharacters,
	]);

	// Round is per encounter; load it whenever the selected encounter changes.
	useEffect(() => {
		void fetchCombatState(encounterId);
	}, [encounterId, fetchCombatState]);

	// Live sync: when any viewer changes this encounter, the backend pushes an
	// event and we re-pull characters, ledger and round so every viewer stays in
	// step.
	useEncounterEvents(encounterId, () => {
		if (!encounterId) return;
		void fetchCharacters(encounterId);
		void fetchLedger(encounterId);
		void fetchCombatState(encounterId);
	});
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

	useEffect(() => {
		const available = libraryCharacters.filter(
			(libChar) =>
				!characters.some((encChar) => encChar.ID === libChar.ID),
		);
		if (available.length === 0) {
			setSelectedAddCharacterId(0);
			return;
		}
		if (!available.some((c) => c.ID === selectedAddCharacterId)) {
			setSelectedAddCharacterId(available[0].ID);
		}
	}, [libraryCharacters, characters, selectedAddCharacterId]);

	const handleEncounterChange = async (event: SelectChangeEvent) => {
		const newId = Number(event.target.value);
		setEncounterId(newId);
		await fetchCharacters(newId);
		await fetchLedger(newId);
	};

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
		[encounterId, fetchCharacters],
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
		[encounterId, fetchCharacters],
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
		[encounterId, fetchCharacters],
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
		[encounterId, setCharacters, fetchCharacters],
	);

	// Removing drops the creature's HP, initiative and conditions for this
	// encounter, and the trash icon sits among the other row controls, so ask
	// first — the other pages already confirm their deletes.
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
		[encounterId, setCharacters, fetchCharacters],
	);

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
		[encounterId, combatBusy, fetchCharacters, fetchCombatState, fetchLedger],
	);

	const nextCharacter = useCallback(() => {
		if (characters.length === 0) return;
		void runCombatAction("/encounters/combat/next-turn", "Failed to advance turn");
	}, [characters.length, runCombatAction]);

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

	// Player view. Anyone who isn't the encounter's DM (a shared member) gets
	// it automatically, with NPC numbers already stripped by the server; the DM
	// can preview it locally. Logged-out viewers own logged-out encounters.
	const me = useMe();
	const currentEncounter = encounters.find((e) => e.ID === encounterId);
	const isOwner =
		!currentEncounter ||
		currentEncounter.OwnerID === (me.loggedIn ? me.discordID : "");
	const [previewAsPlayer, setPreviewAsPlayer] = useState(false);
	const playerView = !isOwner || previewAsPlayer;
	const visibleCharacters = previewAsPlayer
		? redactForPlayers(characters)
		: characters;
	// Members get an already-redacted log from the server; the DM's preview has
	// to apply the same rules locally (drop hidden actors, zero NPC amounts).
	const visibleLedger = previewAsPlayer
		? redactLedgerForPlayers(ledgerEntries)
		: ledgerEntries;
	// Hidden combatants live in their own staging panel, not the turn order.
	const inPlay = visibleCharacters.filter((c) => !c.Hidden);
	const waiting = playerView ? [] : characters.filter((c) => c.Hidden);

	const activeCharacter = inPlay.find((c) => c.IsActive) ?? null;

	const availableLibraryCharacters = libraryCharacters.filter(
		(libChar) => !characters.some((encChar) => encChar.ID === libChar.ID),
	);
	const characterNameByID = useCallback(
		(id: number) => characters.find((c) => c.ID === id)?.Name || "Unknown",
		[characters],
	);
	const formatLogTime = useCallback((timestamp: string) => {
		const date = new Date(timestamp);
		if (Number.isNaN(date.getTime())) {
			return timestamp;
		}
		return date.toLocaleTimeString([], {
			hour: "2-digit",
			minute: "2-digit",
			second: "2-digit",
		});
	}, []);

	// Spacebar advances the turn (the Next button is the visible equivalent).
	// Ignore it while the user is typing or has a control focused, where Space
	// already means something, and ignore auto-repeat from a held key.
	useEffect(() => {
		const handleKeyDown = (e: KeyboardEvent) => {
			if (e.code !== "Space" || e.repeat) return;
			const t = e.target;
			if (
				t instanceof HTMLInputElement ||
				t instanceof HTMLTextAreaElement ||
				t instanceof HTMLSelectElement ||
				t instanceof HTMLButtonElement ||
				(t instanceof HTMLElement &&
					(t.isContentEditable || t.getAttribute("role") === "button"))
			) {
				return;
			}
			e.preventDefault();
			nextCharacter();
		};
		window.addEventListener("keydown", handleKeyDown);
		return () => window.removeEventListener("keydown", handleKeyDown);
	}, [nextCharacter]);

	// Wide enough for the list plus a 360px sidebar without squeezing columns.
	const wide = useMediaQuery((t: Theme) => t.breakpoints.up("lg"));

	const combatBar =
		encounterId > 0 ? (
			<CombatBar
				round={round}
				activeName={activeCharacter?.Name ?? null}
				hasCombatants={inPlay.length > 0}
				busy={combatBusy}
				onStart={startCombat}
				onNext={nextCharacter}
				onReset={endCombat}
				canControl={!playerView}
				hasNpcs={characters.some((c) => c.Type === "npc")}
				onRollNpcInitiative={rollNpcInitiative}
				variant={wide ? "panel" : "bar"}
			/>
		) : null;

	// Add existing characters / NPCs / custom. Rendered once, placed either in
	// the wide-screen sidebar or behind a toggle under the list.
	const addControls = playerView ? null : (
		<Stack spacing={2}>
			<Stack
				direction="row"
				spacing={2}
				alignItems="center"
				flexWrap="wrap"
				useFlexGap
			>
				<FormControlLabel
					sx={{ mr: 0 }}
					control={
						<Switch
							size="small"
							checked={addHidden}
							onChange={(e) => setAddHidden(e.target.checked)}
						/>
					}
					label={<Typography variant="body2">Add hidden</Typography>}
					title="Stage what you add next: invisible to players and out of the turn order until revealed"
				/>
				{addHidden && (
					<TextField
						label="Arrives round"
						type="number"
						size="small"
						value={arrivalRound}
						placeholder="Manual"
						onChange={(e) => setArrivalRound(e.target.value)}
						slotProps={{
							htmlInput: { min: 1 },
							inputLabel: { shrink: true },
						}}
						sx={{ width: 130 }}
					/>
				)}
				{addHidden && (
					<Typography variant="caption" color="text.secondary">
						{arrivalRound.trim()
							? "Revealed automatically when that round begins"
							: "Revealed when you click Reveal"}
					</Typography>
				)}
			</Stack>
			<Stack
				direction="row"
				spacing={2}
				alignItems="center"
				flexWrap="wrap"
				useFlexGap
			>
				<AddCharacterControl
					availableLibraryCharacters={availableLibraryCharacters}
					selectedAddCharacterId={selectedAddCharacterId}
					setSelectedAddCharacterId={setSelectedAddCharacterId}
					addExistingCharacterToEncounter={addExistingCharacterToEncounter}
					encounterId={encounterId}
				/>
			</Stack>
			<Stack
				direction="row"
				spacing={2}
				alignItems="center"
				flexWrap="wrap"
				useFlexGap
			>
				<AddNpcControl
					selectedNpc={selectedAddNpc}
					setSelectedNpc={setSelectedAddNpc}
					addNpcToEncounter={addNpcToEncounter}
					encounterId={encounterId}
				/>
			</Stack>
			<Box>
				<Typography
					variant="subtitle2"
					color="text.secondary"
					gutterBottom
				>
					Add Custom Character
				</Typography>
				<AddCustomCharacterControl
					addCustomCharacterToEncounter={
						addCustomCharacterToEncounter
					}
					encounterId={encounterId}
				/>
			</Box>
		</Stack>
	);

	const main = (
		<Stack spacing={2}>
			{/* Header line: which encounter, and the DM's player-preview
			    switch, on one compact row. */}
			<Stack
				direction="row"
				alignItems="center"
				spacing={2}
				useFlexGap
			>
				{/* Never wraps: the picker shrinks so the switch stays beside it. */}
				<FormControl size="small" sx={{ minWidth: 0, flex: "0 1 320px" }}>
					<InputLabel id="encounter-label">Encounter</InputLabel>
					<Select
						labelId="encounter-label"
						value={String(encounterId)}
						label="Encounter"
						onChange={handleEncounterChange}
						sx={{ fontWeight: 600 }}
					>
						{encounters.map((enc) => (
							<MenuItem key={enc.ID} value={String(enc.ID)}>
								{enc.Name}
							</MenuItem>
						))}
					</Select>
				</FormControl>
				{isOwner && encounterId > 0 && (
					// A pill that lights up while previewing, so the DM can't forget
					// they're looking at the redacted view. The eye pairs with the
					// "hide from players" eye-off on rows.
					<ButtonBase
						aria-pressed={previewAsPlayer}
						onClick={() => setPreviewAsPlayer((p) => !p)}
						title="See the encounter the way your players do: NPC AC, HP and to-hit hidden"
						sx={{
							ml: "auto",
							flexShrink: 0,
							whiteSpace: "nowrap",
							gap: 0.75,
							pl: 1.25,
							pr: 1.5,
							py: 0.75,
							borderRadius: 999,
							border: 1,
							typography: "body2",
							fontWeight: 600,
							transition:
								"background-color 0.2s, border-color 0.2s, color 0.2s, box-shadow 0.2s",
							"&:focus-visible": { outline: 2, outlineColor: "primary.main", outlineOffset: 2 },
							...(previewAsPlayer
								? {
										borderColor: "primary.main",
										color: "primary.main",
										bgcolor: tint("primary", 0.16),
										boxShadow: (t) => `0 0 0 3px ${tint("primary", 0.12)(t)}`,
										"&:hover": { bgcolor: tint("primary", 0.24) },
									}
								: {
										borderColor: "divider",
										color: "text.secondary",
										"&:hover": {
											borderColor: "text.secondary",
											color: "text.primary",
										},
									}),
						}}
					>
						{previewAsPlayer ? (
							<VisibilityIcon fontSize="small" />
						) : (
							<VisibilityOutlinedIcon fontSize="small" />
						)}
						<Box component="span" sx={{ display: { xs: "none", sm: "inline" } }}>
							{previewAsPlayer ? "Previewing as player" : "Preview as player"}
						</Box>
						<Box component="span" sx={{ display: { xs: "inline", sm: "none" } }}>
							Player view
						</Box>
						{previewAsPlayer && (
							<Box
								aria-hidden
								sx={{
									width: 7,
									height: 7,
									borderRadius: "50%",
									bgcolor: "primary.main",
									"@keyframes previewPulse": {
										"0%, 100%": { opacity: 1, transform: "scale(1)" },
										"50%": { opacity: 0.35, transform: "scale(0.7)" },
									},
									animation: "previewPulse 1.6s ease-in-out infinite",
									"@media (prefers-reduced-motion: reduce)": { animation: "none" },
								}}
							/>
						)}
					</ButtonBase>
				)}
			</Stack>
			{!isOwner && (
				<Typography variant="body2" color="text.secondary">
					Player view — the DM runs this encounter. You can update your
					characters and end your turn.
				</Typography>
			)}
			{composedError && (
				<Typography color="error">
					{composedError}
				</Typography>
			)}
			{actionError && (
				<Typography color="error">{actionError}</Typography>
			)}
			{/* Column header for the rows. Hidden on phones, where each row
			    carries its own labels; padding mirrors CharacterRow's. */}
			{inPlay.length > 0 && (
				<Box
					aria-hidden
					sx={{
						display: { xs: "none", md: "grid" },
						gridTemplateColumns: ROW_COLUMNS,
						columnGap: 1,
						pl: "20px",
						pr: "17px",
						mb: "-8px !important",
					}}
				>
					{ROW_HEADERS.map((h, i) => (
						<Typography
							key={i}
							variant="caption"
							color="text.secondary"
							sx={{
								fontWeight: 600,
								textTransform: "uppercase",
								letterSpacing: "0.06em",
								textAlign: i === 0 ? "left" : "center",
								pl: i === 0 ? 0.75 : 0,
							}}
						>
							{h}
						</Typography>
					))}
				</Box>
			)}
			{/* Character Rows */}
			<Stack spacing={1}>
				{/* Same order as the backend's turn logic (initiative DESC,
				    character_id ASC) so ties display in the order they act. */}
				{[...inPlay]
					.sort((a, b) => b.Initiative - a.Initiative || a.ID - b.ID)
					.map((character) => (
						<div key={character.ID} style={{ width: "100%" }}>
							<CharacterRow
								character={character}
								setCharacters={setCharacters}
								onGiveTurn={setActiveCharacter}
								onSave={saveCharacter}
								onRemove={() => removeCharacter(character)}
								onHide={() => void setVisibility(character, true)}
								conditionCatalog={conditionCatalog}
								onAddCondition={addCondition}
								onRemoveCondition={removeCondition}
								onSetReaction={setReaction}
								playerView={playerView}
								onSetDeathSaves={setDeathSaves}
							/>
						</div>
					))}
			</Stack>
			{!playerView && (
				<HiddenCombatants
					waiting={waiting}
					round={round}
					onReveal={(c) => void setVisibility(c, false)}
					onSchedule={(c, r) => void setVisibility(c, true, r)}
					onRemove={(c) => void removeCharacter(c)}
				/>
			)}
			{!wide && combatBar}
			{!wide && addControls && (
				// Narrow screens: tucked behind a single unobtrusive toggle so
				// it doesn't dominate the view.
				<Box>
					<Button
						size="small"
						variant="text"
						onClick={() => setShowAddControls((prev) => !prev)}
						startIcon={
							<ExpandMoreIcon
								sx={{
									transform: showAddControls ? "none" : "rotate(-90deg)",
									transition: "transform 0.2s",
								}}
							/>
						}
					>
						Add characters & NPCs
					</Button>
					<Collapse in={showAddControls}>
						<Box mt={1}>{addControls}</Box>
					</Collapse>
				</Box>
			)}
			{isLoading && characters.length === 0 && (
				<Typography color="text.secondary">
					Loading...
				</Typography>
			)}
			<Accordion
				disableGutters
				elevation={0}
				slotProps={{ transition: { unmountOnExit: true } }}
				sx={{
					border: 1,
					borderColor: "divider",
					borderRadius: 2,
					"&:before": { display: "none" },
				}}
			>
				<AccordionSummary expandIcon={<ExpandMoreIcon />}>
					<Typography fontWeight={600}>
						Combat Log
						{visibleLedger.length > 0
							? ` (${visibleLedger.length})`
							: ""}
					</Typography>
				</AccordionSummary>
				<AccordionDetails>
					<CombatLog
						ledgerEntries={visibleLedger}
						formatLogTime={formatLogTime}
						characterNameByID={characterNameByID}
					/>
				</AccordionDetails>
			</Accordion>
		</Stack>
	);

	if (!wide || (!combatBar && !addControls)) return main;

	// Wide screens: the round tracker and add card live in a sticky sidebar in
	// the whitespace to the right of the initiative list.
	return (
		<Box
			sx={{
				display: "grid",
				gridTemplateColumns: "minmax(0, 1fr) 360px",
				columnGap: 3,
				alignItems: "start",
			}}
		>
			{main}
			<Stack
				spacing={2}
				component="aside"
				sx={{
					position: "sticky",
					top: 80, // below the 64px AppBar
					maxHeight: "calc(100vh - 96px)",
					overflowY: "auto",
				}}
			>
				{combatBar}
				{addControls && (
					<Paper
						elevation={0}
						sx={{ p: 2, border: 1, borderColor: "divider" }}
					>
						<Typography fontWeight={600} gutterBottom>
							Add characters & NPCs
						</Typography>
						{addControls}
					</Paper>
				)}
			</Stack>
		</Box>
	);
};
