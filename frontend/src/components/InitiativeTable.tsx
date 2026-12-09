import type React from "react";
import { Box, Stack, Typography } from "@mui/material";
import { CharacterRow, ROW_COLUMNS, ROW_HEADERS } from "./CharacterRow";
import type { Character, ConditionInfo } from "./CharacterList";

export interface InitiativeTableProps {
	// In-play combatants (staged/hidden ones are rendered elsewhere), unsorted.
	characters: Character[];
	setCharacters: React.Dispatch<React.SetStateAction<Character[]>>;
	onGiveTurn: (characterID: number) => void;
	onSave: (character: Character) => void;
	onRemove: (character: Character) => void;
	onHide: (character: Character) => void;
	conditionCatalog: ConditionInfo[];
	onAddCondition: (
		characterID: number,
		condition: string,
		durationRounds: number | null,
		level: number | null,
		note?: string,
	) => void;
	onRemoveCondition: (conditionID: number) => void;
	onSetReaction: (characterID: number, used: boolean) => void;
	playerView: boolean;
	onSetDeathSaves: (
		characterID: number,
		successes: number,
		failures: number,
	) => void;
}

// Column header + the initiative rows. Rows are sorted the same way the backend
// orders turns (initiative DESC, character_id ASC) so ties display in the order
// they act.
export const InitiativeTable: React.FC<InitiativeTableProps> = ({
	characters,
	setCharacters,
	onGiveTurn,
	onSave,
	onRemove,
	onHide,
	conditionCatalog,
	onAddCondition,
	onRemoveCondition,
	onSetReaction,
	playerView,
	onSetDeathSaves,
}) => (
	<>
		{/* Column header for the rows. Hidden on phones, where each row
		    carries its own labels; padding mirrors CharacterRow's. */}
		{characters.length > 0 && (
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
		<Stack spacing={1}>
			{[...characters]
				.sort((a, b) => b.Initiative - a.Initiative || a.ID - b.ID)
				.map((character) => (
					<div key={character.ID} style={{ width: "100%" }}>
						<CharacterRow
							character={character}
							setCharacters={setCharacters}
							onGiveTurn={onGiveTurn}
							onSave={onSave}
							onRemove={() => onRemove(character)}
							onHide={() => onHide(character)}
							conditionCatalog={conditionCatalog}
							onAddCondition={onAddCondition}
							onRemoveCondition={onRemoveCondition}
							onSetReaction={onSetReaction}
							playerView={playerView}
							onSetDeathSaves={onSetDeathSaves}
						/>
					</div>
				))}
		</Stack>
	</>
);
