import type React from "react";
import { Typography } from "@mui/material";

// Per-row caption, shown only on narrow screens where there's no header row.
export function StatLabel({ children }: { children: React.ReactNode }) {
	return (
		<Typography
			component="div"
			variant="caption"
			color="text.secondary"
			sx={{
				display: { xs: "block", md: "none" },
				fontWeight: 600,
				lineHeight: 1.2,
				mb: 0.25,
			}}
		>
			{children}
		</Typography>
	);
}
