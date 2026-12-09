import { useState, useCallback } from "react";
import { apiGet } from "../lib/http";

// Locally define LedgerEntry interface for combat log entries
export interface LedgerEntry {
	id: number;
	encounter_id: number;
	actor_id: number;
	actor_name: string; // Added for easier display in the log
	// actor_type ("pc" | "npc") and actor_hidden come from the server and let
	// the DM's player preview redact the log the same way the server does for
	// members. A member's entries are already redacted: amounts on NPCs are 0
	// and entries for hidden actors never arrive.
	actor_type: string;
	actor_hidden: boolean;
	target_id: number | null;
	target_name: string | null; // Added for easier display in the log
	action_type: string;
	hp_change: number;
	description: string;
	created_at: string; // ISO timestamp
}

export function useCombatLog() {
	const [ledgerEntries, setLedgerEntries] = useState<LedgerEntry[]>([]);

	const fetchLedger = useCallback(async (encId: number) => {
		if (!encId) {
			setLedgerEntries([]);
			return;
		}
		try {
			const payload = await apiGet<{
				status?: string;
				entries?: LedgerEntry[];
				message?: string;
			}>(`/encounters/ledger?encounter_id=${encId}`);
			if (payload.status !== "success") {
				throw new Error(payload.message || "Failed to load combat log");
			}
			setLedgerEntries(
				Array.isArray(payload.entries) ? payload.entries : [],
			);
		} catch {
			setLedgerEntries([]);
		}
	}, []);

	return {
		ledgerEntries,
		setLedgerEntries,
		fetchLedger,
	};
}
