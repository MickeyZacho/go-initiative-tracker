import React from "react";
import { Box, InputBase } from "@mui/material";

// Fields a row lets the DM edit in place.
export type EditableFieldName =
	| "Name"
	| "ArmorClass"
	| "CurrentHP"
	| "MaxHP"
	| "Initiative"
	| "ToHitModifier"
	| "TempHP";

export interface EditableFieldProps {
	value: string | number;
	type: "text" | "number";
	isEditing: boolean;
	onStartEdit: () => void;
	onChange: (v: string) => void;
	onBlur: () => void;
	onKeyDown: (e: React.KeyboardEvent<HTMLInputElement>) => void;
	width: number;
	ariaLabel: string;
	strong?: boolean;
	placeholder?: string;
	hint?: string;
	readOnly?: boolean;
	// Fill the cell instead of capping at width (the name column). It still
	// ellipsizes, but only when the column itself runs out of room.
	fluid?: boolean;
}

// Click-to-edit value: shows the value with a dashed underline, swaps to an
// input while editing. Enter commits, Escape cancels (handled by onKeyDown).
export const EditableField: React.FC<EditableFieldProps> = ({
	value,
	type,
	isEditing,
	onStartEdit,
	onChange,
	onBlur,
	onKeyDown,
	width,
	ariaLabel,
	strong,
	placeholder,
	hint,
	readOnly,
	fluid,
}) =>
	readOnly ? (
		<Box
			component="span"
			sx={{
				display: "inline-block",
				px: 0.75,
				fontWeight: strong ? 600 : 500,
				fontSize: strong ? "1.05rem" : "1rem",
				whiteSpace: "nowrap",
			}}
		>
			{value}
		</Box>
	) : isEditing ? (
		<InputBase
			type={type}
			value={String(value)}
			placeholder={placeholder}
			title={hint}
			autoFocus
			onChange={(e) => onChange(e.target.value)}
			onBlur={onBlur}
			onKeyDown={onKeyDown}
			inputProps={{ "aria-label": ariaLabel }}
			sx={{
				...(fluid ? { flex: "1 1 auto", minWidth: 0 } : { width }),
				px: 0.75,
				border: 1,
				borderColor: "primary.main",
				borderRadius: 1,
				fontWeight: strong ? 600 : 500,
				fontSize: strong ? "1.05rem" : "1rem",
			}}
		/>
	) : (
		<Box
			component="span"
			role="button"
			tabIndex={0}
			aria-label={`${ariaLabel}: ${value}. Click to edit`}
			onClick={onStartEdit}
			onFocus={onStartEdit}
			title={hint}
			sx={{
				display: "inline-block",
				minWidth: fluid ? 0 : 28,
				maxWidth: fluid ? "100%" : width + 40,
				flex: fluid ? "0 1 auto" : undefined,
				px: 0.75,
				borderRadius: 1,
				// The editable hint only appears while hovering the row, so a table
				// of numbers doesn't read as a wall of underlines.
				borderBottom: "1px dashed transparent",
				".character-row:hover &, &:focus-visible": {
					borderBottomColor: "text.disabled",
				},
				// Touchscreens never hover, so show the hint all the time there.
				"@media (hover: none)": { borderBottomColor: "text.disabled" },
				cursor: "text",
				fontWeight: strong ? 600 : 500,
				fontSize: strong ? "1.05rem" : "1rem",
				whiteSpace: "nowrap",
				overflow: "hidden",
				textOverflow: "ellipsis",
				verticalAlign: "bottom",
				"&:hover": { bgcolor: "action.hover" },
			}}
		>
			{value}
		</Box>
	);
