import { Box } from "@mui/material";

// Thin bar under the HP numbers: the state of the fight at a glance. Thresholds
// follow the table's "bloodied" convention (half HP).
export function HpBar({ current, max }: { current: number; max: number }) {
	const ratio = max > 0 ? Math.max(0, Math.min(1, current / max)) : 0;
	const color =
		ratio > 0.5 ? "success.main" : ratio > 0.25 ? "warning.main" : "error.main";
	return (
		<Box
			aria-hidden
			sx={{
				mt: 0.5,
				mx: "auto",
				width: "100%",
				maxWidth: 104,
				height: 4,
				borderRadius: 2,
				bgcolor: "action.selected",
				overflow: "hidden",
			}}
		>
			<Box
				sx={{
					height: "100%",
					width: `${ratio * 100}%`,
					bgcolor: color,
					transition: "width 0.3s, background-color 0.3s",
				}}
			/>
		</Box>
	);
}
