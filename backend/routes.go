package main

import "net/http"

// route registers a handler at a Go 1.22 method pattern ("POST /encounters/save").
// The method lives in the pattern so the mux answers the wrong verb with a 405
// and each handler no longer has to check r.Method itself.
//
// CORS, the request-body cap and panic recovery are applied once to the whole
// mux in newRouter rather than per route. That has to happen outside the mux:
// method patterns do not match an OPTIONS preflight, so a per-route wrapper
// would never see the preflight request.
func route(mux *http.ServeMux, pattern string, h http.HandlerFunc) {
	mux.HandleFunc(pattern, h)
}

// newRouter builds the API surface. Every route carries its method here; "/{$}"
// is the exact root only, so an unknown path is a 404 instead of being swallowed
// by the index redirect.
func newRouter() http.Handler {
	mux := http.NewServeMux()

	route(mux, "GET /{$}", indexHandler)

	// Characters and encounters.
	route(mux, "POST /save-character", saveCharacterHandler)
	route(mux, "POST /add-character-to-encounter", addCharacterToEncounterHandler)
	route(mux, "POST /remove-character-from-encounter", removeCharacterFromEncounterHandler)
	route(mux, "GET /characters", apiCharactersHandler)
	route(mux, "GET /characters/library", apiLibraryCharactersHandler)
	route(mux, "POST /characters/library/save", apiSaveLibraryCharacterHandler)
	route(mux, "POST /characters/library/delete", apiDeleteLibraryCharacterHandler)
	route(mux, "GET /encounters", apiEncountersHandler)
	route(mux, "POST /encounters/save", apiSaveEncounterHandler)
	route(mux, "POST /encounters/delete", apiDeleteEncounterHandler)

	// Combat.
	route(mux, "POST /encounters/combat/start", apiStartCombatHandler)
	route(mux, "POST /encounters/combat/setup", apiResetCombatHandler)
	route(mux, "POST /encounters/combat/next-turn", apiNextTurnHandler)
	route(mux, "POST /encounters/combat/set-active", apiSetActiveHandler)
	route(mux, "POST /encounters/combat/roll-npc-initiative", apiRollNpcInitiativeHandler)
	route(mux, "POST /encounters/combat/death-saves", apiSetDeathSavesHandler)
	route(mux, "GET /encounters/combat/state", apiCombatStateHandler)
	route(mux, "POST /encounters/combat/reaction", apiSetReactionHandler)
	route(mux, "POST /encounters/combat/visibility", apiSetVisibilityHandler)

	// Conditions, ledger and the live event stream.
	route(mux, "GET /encounters/conditions/catalog", apiConditionCatalogHandler)
	route(mux, "POST /encounters/conditions/add", apiAddConditionHandler)
	route(mux, "POST /encounters/conditions/remove", apiRemoveConditionHandler)
	route(mux, "GET /encounters/ledger", apiEncounterLedgerHandler)
	route(mux, "GET /encounters/events", apiEncounterEventsHandler)

	// Encounter sharing (members).
	route(mux, "GET /encounters/members", apiEncounterMembersHandler)
	route(mux, "POST /encounters/members/add", apiAddEncounterMemberHandler)
	route(mux, "POST /encounters/members/remove", apiRemoveEncounterMemberHandler)

	// NPC templates.
	route(mux, "GET /npcs/templates", apiNpcTemplatesHandler)
	route(mux, "GET /npcs/templates/facets", apiNpcTemplateFacetsHandler)
	route(mux, "POST /npcs/templates/save", apiSaveNpcTemplateHandler)
	route(mux, "POST /npcs/templates/delete", apiDeleteNpcTemplateHandler)
	route(mux, "POST /npcs/templates/create-character", apiCreateCharacterFromTemplateHandler)

	// Friends.
	route(mux, "GET /friends", apiFriendsHandler)
	route(mux, "GET /friends/requests", apiFriendRequestsHandler)
	route(mux, "POST /friends/request", apiSendFriendRequestHandler)
	route(mux, "POST /friends/accept", apiAcceptFriendHandler)
	route(mux, "POST /friends/decline", apiRemoveFriendHandler)
	route(mux, "POST /friends/remove", apiRemoveFriendHandler)

	// Session and per-user settings. The theme handler reads on GET and saves on
	// POST, so its pattern carries no method and it keeps its own default 405.
	route(mux, "GET /me", apiMeHandler)
	route(mux, "/user/theme", apiUserThemeHandler)
	route(mux, "GET /version", apiVersionHandler)
	route(mux, "GET /login/discord", discordLoginHandler)
	route(mux, "GET /auth/discord/callback", discordCallbackHandler)
	route(mux, "POST /logout", logoutHandler)

	return loggingMiddleware(mux)
}
