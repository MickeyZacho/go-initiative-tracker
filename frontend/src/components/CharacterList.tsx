import { useState, useEffect, useCallback } from "react";
import ExpandMoreIcon from "@mui/icons-material/ExpandMore";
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
	Collapse,
	FormControlLabel,
	Switch,
	TextField,
	useMediaQuery,
	type Theme,
} from "@mui/material";
import { AddCharacterControl } from "./AddCharacterControl";
import { AddNpcControl } from "./AddNpcControl";
import { AddCustomCharacterControl } from "./AddCustomCharacterControl";
import { CombatLog } from "./CombatLog";
import { CombatBar } from "./CombatBar";
import { CombatSidebar } from "./CombatSidebar";
import { HiddenCombatants } from "./HiddenCombatants";
import { InitiativeTable } from "./InitiativeTable";
import { PlayerPreviewToggle } from "./PlayerPreviewToggle";

import { useCombatSetup } from "../hooks/useCombatSetup";
import { useCombatActions } from "../hooks/useCombatActions";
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

interface CharacterListProps {
	initialEncounterId?: number | null;
}

// CharacterList composes the combat screen: data + live sync (useCombatSetup),
// mutations (useCombatActions), and the presentational pieces. It owns only the
// view state that is genuinely local: what's collapsed, and whether the DM is
// previewing the player view.
export const CharacterList: React.FC<CharacterListProps> = ({
	initialEncounterId,
}) => {
	const {
		encounters,
		encounterId,
		handleEncounterChange,
		characters,
		setCharacters,
		fetchCharacters,
		ledgerEntries,
		fetchLedger,
		round,
		fetchCombatState,
		combatBusy,
		setCombatBusy,
		selectedAddNpc,
		setSelectedAddNpc,
		selectedAddCharacterId,
		setSelectedAddCharacterId,
		availableLibraryCharacters,
		fetchLibraryCharacters,
		showAddControls,
		setShowAddControls,
		addHidden,
		setAddHidden,
		arrivalRound,
		setArrivalRound,
		staging,
		conditionCatalog,
		actionError,
		setActionError,
		isLoading,
		composedError,
	} = useCombatSetup(initialEncounterId);

	const {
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
		nextCharacter,
		startCombat,
		endCombat,
		rollNpcInitiative,
	} = useCombatActions({
		encounterId,
		characterCount: characters.length,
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
	});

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
				<Typography variant="subtitle2" color="text.secondary" gutterBottom>
					Add Custom Character
				</Typography>
				<AddCustomCharacterControl
					addCustomCharacterToEncounter={addCustomCharacterToEncounter}
					encounterId={encounterId}
				/>
			</Box>
		</Stack>
	);

	const main = (
		<Stack spacing={2}>
			{/* Header line: which encounter, and the DM's player-preview
			    switch, on one compact row. */}
			<Stack direction="row" alignItems="center" spacing={2} useFlexGap>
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
					<PlayerPreviewToggle
						previewAsPlayer={previewAsPlayer}
						onToggle={() => setPreviewAsPlayer((p) => !p)}
					/>
				)}
			</Stack>
			{!isOwner && (
				<Typography variant="body2" color="text.secondary">
					Player view — the DM runs this encounter. You can update your
					characters and end your turn.
				</Typography>
			)}
			{composedError && <Typography color="error">{composedError}</Typography>}
			{actionError && <Typography color="error">{actionError}</Typography>}
			<InitiativeTable
				characters={inPlay}
				setCharacters={setCharacters}
				onGiveTurn={setActiveCharacter}
				onSave={saveCharacter}
				onRemove={(character) => void removeCharacter(character)}
				onHide={(character) => void setVisibility(character, true)}
				conditionCatalog={conditionCatalog}
				onAddCondition={addCondition}
				onRemoveCondition={removeCondition}
				onSetReaction={setReaction}
				playerView={playerView}
				onSetDeathSaves={setDeathSaves}
			/>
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
				<Typography color="text.secondary">Loading...</Typography>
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
						{visibleLedger.length > 0 ? ` (${visibleLedger.length})` : ""}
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
			<CombatSidebar combatBar={combatBar} addControls={addControls} />
		</Box>
	);
};
