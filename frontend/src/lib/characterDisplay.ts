// Copy-and-display helpers shared by the combat row and its cells.

// Chip color for a player-view health bucket (see lib/playerView.ts).
export const HEALTH_COLOR: Record<
	string,
	"success" | "warning" | "error" | "default"
> = {
	Healthy: "success",
	Wounded: "warning",
	Bloodied: "error",
	Down: "default",
};

// Signed display for a modifier: +3, -1, +0.
export function formatModifier(n: number): string {
	return n >= 0 ? `+${n}` : String(n);
}
