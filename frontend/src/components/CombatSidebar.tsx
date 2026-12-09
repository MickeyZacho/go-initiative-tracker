import type React from "react";
import { Paper, Stack, Typography } from "@mui/material";

export interface CombatSidebarProps {
	// The round tracker / combat bar, already rendered for the panel variant.
	combatBar: React.ReactNode;
	// "Add characters & NPCs" controls; null in the player view.
	addControls: React.ReactNode | null;
}

// Wide screens: the round tracker and the add card live in a sticky sidebar in
// the whitespace to the right of the initiative list.
export function CombatSidebar({ combatBar, addControls }: CombatSidebarProps) {
	return (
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
				<Paper elevation={0} sx={{ p: 2, border: 1, borderColor: "divider" }}>
					<Typography fontWeight={600} gutterBottom>
						Add characters & NPCs
					</Typography>
					{addControls}
				</Paper>
			)}
		</Stack>
	);
}
