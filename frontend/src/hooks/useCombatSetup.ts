import { useCallback, useEffect, useState } from "react";
import type { SelectChangeEvent } from "@mui/material/Select";
import { apiGetArray } from "../lib/http";
import { useEncounters } from "./useEncounters";
import { useCharacters } from "./useCharacters";
import { useCombatLog } from "./useCombatLog";
import { useCombatState } from "./useCombatState";
import { useEncounterEvents } from "./useEncounterEvents";
import type { NpcTemplate } from "./useNpcTemplates";
import type {
	Character,
	ConditionInfo,
} from "../components/CharacterList";

// useCombatSetup owns the data a combat screen displays: the encounter list and
// selection, the rows, the round, the ledger, the character library and the
// condition catalog — plus the initial fetches and the SSE wiring that keeps
// every viewer in step. Mutations live in useCombatActions.
export function useCombatSetup(initialEncounterId?: number | null) {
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
	const [selectedAddNpc, setSelectedAddNpc] = useState<NpcTemplate | null>(null);

	// Combat Log
	const { ledgerEntries, fetchLedger } = useCombatLog();

	// Round counter
	const { round, fetchCombatState } = useCombatState();
	const [combatBusy, setCombatBusy] = useState(false);

	// Local state
	const [libraryCharacters, setLibraryCharacters] = useState<Character[]>([]);
	const [conditionCatalog, setConditionCatalog] = useState<ConditionInfo[]>([]);
	const [actionError, setActionError] = useState<string>("");
	const [selectedAddCharacterId, setSelectedAddCharacterId] = useState<number>(0);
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

	useEffect(() => {
		const available = libraryCharacters.filter(
			(libChar) => !characters.some((encChar) => encChar.ID === libChar.ID),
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

	// Library characters not already in this encounter: the add picker's options.
	const availableLibraryCharacters = libraryCharacters.filter(
		(libChar) => !characters.some((encChar) => encChar.ID === libChar.ID),
	);

	return {
		// encounters
		encounters,
		encounterId,
		setEncounterId,
		handleEncounterChange,
		// rows / log / round
		characters,
		setCharacters,
		fetchCharacters,
		ledgerEntries,
		fetchLedger,
		round,
		fetchCombatState,
		combatBusy,
		setCombatBusy,
		// add controls
		selectedAddNpc,
		setSelectedAddNpc,
		selectedAddCharacterId,
		setSelectedAddCharacterId,
		availableLibraryCharacters,
		libraryCharacters,
		fetchLibraryCharacters,
		showAddControls,
		setShowAddControls,
		addHidden,
		setAddHidden,
		arrivalRound,
		setArrivalRound,
		staging,
		// conditions
		conditionCatalog,
		// status
		actionError,
		setActionError,
		isLoading,
		composedError,
	};
}
