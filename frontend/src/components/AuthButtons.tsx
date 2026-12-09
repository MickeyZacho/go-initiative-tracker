import React from "react";
import {
	Avatar,
	Box,
	Button,
	IconButton,
	Menu,
	MenuItem,
	Typography,
} from "@mui/material";
import { apiGet, apiPost } from "../lib/http";

const AuthButtons: React.FC = () => {
	const [username, setUsername] = React.useState<string>("");
	const [loggedIn, setLoggedIn] = React.useState<boolean>(false);
	const [discordID, setDiscordID] = React.useState<string>("");
	const [avatar, setAvatar] = React.useState<string>("");
	const [menuAnchor, setMenuAnchor] = React.useState<HTMLElement | null>(null);

	// Logout is a POST: the backend rejects GET so a third-party page cannot
	// sign the user out. Reload afterwards so every view drops the old identity.
	const handleLogout = async () => {
		setMenuAnchor(null);
		try {
			await apiPost("/logout");
		} finally {
			window.location.href = "/";
		}
	};

	React.useEffect(() => {
		let mounted = true;
		apiGet<{
			loggedIn?: boolean;
			username?: string;
			discordID?: string;
			avatar?: string;
		}>("/me")
			.then((data) => {
				if (!mounted) return;
				setLoggedIn(Boolean(data.loggedIn));
				setUsername(data.username || "");
				setDiscordID(data.discordID || "");
				setAvatar(data.avatar || "");
			})
			.catch(() => {
				if (!mounted) return;
				setLoggedIn(false);
				setUsername("");
				setDiscordID("");
				setAvatar("");
			});
		return () => {
			mounted = false;
		};
	}, []);

	const avatarUrl =
		discordID && avatar
			? `https://cdn.discordapp.com/avatars/${discordID}/${avatar}.png`
			: undefined;

	if (!loggedIn) {
		return (
			<Button
				size="small"
				variant="contained"
				onClick={() => {
					window.location.href = "/api/login/discord";
				}}
			>
				<Box component="span" sx={{ display: { xs: "none", sm: "inline" } }}>
					Log in with Discord
				</Box>
				<Box component="span" sx={{ display: { xs: "inline", sm: "none" } }}>
					Log in
				</Box>
			</Button>
		);
	}

	// Logged in: identity is conveyed by the avatar alone, which stays fixed in
	// place. The logout button is positioned absolutely to the right of the
	// avatar and slides in on hover/focus. It's a descendant of the container, so
	// hovering the button keeps the reveal open even though it sits outside the
	// avatar's box.
	//
	// Touchscreens can't hover, so there the avatar is a button that opens a
	// small menu with the logout instead (the hover reveal is mouse-only).
	return (
		<Box
			sx={{
				position: "relative",
				display: "inline-flex",
				alignItems: "center",
				flexShrink: 0,
				"@media (hover: hover)": {
					"&:hover .logout-reveal, &:focus-within .logout-reveal": {
						opacity: 1,
						pointerEvents: "auto",
						transform: "translate(0, -50%)",
					},
				},
			}}
		>
			<IconButton
				aria-label={`Account${username ? `: ${username}` : ""}`}
				aria-haspopup="menu"
				onClick={(e) => {
					if (window.matchMedia?.("(hover: none)").matches) {
						setMenuAnchor(e.currentTarget);
					}
				}}
				sx={{ p: 0 }}
			>
				<Avatar
					src={avatarUrl}
					alt={username || "User avatar"}
					sx={{ width: 36, height: 36, flexShrink: 0 }}
				>
					{(username || "A").charAt(0).toUpperCase()}
				</Avatar>
			</IconButton>
			<Menu
				anchorEl={menuAnchor}
				open={menuAnchor !== null}
				onClose={() => setMenuAnchor(null)}
				anchorOrigin={{ vertical: "bottom", horizontal: "right" }}
				transformOrigin={{ vertical: "top", horizontal: "right" }}
			>
				{username && (
					<MenuItem disabled sx={{ "&.Mui-disabled": { opacity: 1 } }}>
						<Typography variant="body2" fontWeight={600}>
							{username}
						</Typography>
					</MenuItem>
				)}
				<MenuItem
					onClick={() => void handleLogout()}
					sx={{ color: "error.main" }}
				>
					Log out
				</MenuItem>
			</Menu>
			<Button
				className="logout-reveal"
				size="small"
				color="error"
				variant="outlined"
				onClick={() => void handleLogout()}
				sx={{
					position: "absolute",
					left: "100%",
					top: "50%",
					ml: 1,
					px: 1.75,
					borderRadius: 999,
					textTransform: "none",
					bgcolor: "background.paper",
					opacity: 0,
					pointerEvents: "none",
					transform: "translate(-8px, -50%)",
					transition: "opacity 0.2s ease, transform 0.2s ease",
					whiteSpace: "nowrap",
					"&:hover": { bgcolor: "error.main", color: "error.contrastText" },
					// Invisible bridge spanning the gap back to the avatar so the
					// pointer never crosses dead space and the reveal stays open.
					"&::before": {
						content: '""',
						position: "absolute",
						top: 0,
						bottom: 0,
						right: "100%",
						width: 16,
					},
				}}
			>
				Logout
			</Button>
		</Box>
	);
};

export default AuthButtons;
