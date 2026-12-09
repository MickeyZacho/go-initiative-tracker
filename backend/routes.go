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

// newRouter builds the API surface for one server (its DAO set). Every route
// carries its method here; "/{$}" is the exact root only, so an unknown path is
// a 404 instead of being swallowed by the index redirect.
func newRouter(srv *server) http.Handler {
	mux := http.NewServeMux()

	route(mux, "GET /{$}", srv.indexHandler)

	// Characters and encounters.
	route(mux, "POST /save-character", srv.saveCharacterHandler)
	route(mux, "POST /add-character-to-encounter", srv.addCharacterToEncounterHandler)
	route(mux, "POST /remove-character-from-encounter", srv.removeCharacterFromEncounterHandler)
	route(mux, "GET /characters", srv.apiCharactersHandler)
	route(mux, "GET /characters/library", srv.apiLibraryCharactersHandler)
	route(mux, "POST /characters/library/save", srv.apiSaveLibraryCharacterHandler)
	route(mux, "POST /characters/library/delete", srv.apiDeleteLibraryCharacterHandler)
	route(mux, "GET /encounters", srv.apiEncountersHandler)
	route(mux, "POST /encounters/save", srv.apiSaveEncounterHandler)
	route(mux, "POST /encounters/delete", srv.apiDeleteEncounterHandler)

	// Combat.
	route(mux, "POST /encounters/combat/start", srv.apiStartCombatHandler)
	route(mux, "POST /encounters/combat/setup", srv.apiResetCombatHandler)
	route(mux, "POST /encounters/combat/next-turn", srv.apiNextTurnHandler)
	route(mux, "POST /encounters/combat/set-active", srv.apiSetActiveHandler)
	route(mux, "POST /encounters/combat/roll-npc-initiative", srv.apiRollNpcInitiativeHandler)
	route(mux, "POST /encounters/combat/death-saves", srv.apiSetDeathSavesHandler)
	route(mux, "GET /encounters/combat/state", srv.apiCombatStateHandler)
	route(mux, "POST /encounters/combat/reaction", srv.apiSetReactionHandler)
	route(mux, "POST /encounters/combat/visibility", srv.apiSetVisibilityHandler)

	// Conditions, ledger and the live event stream.
	route(mux, "GET /encounters/conditions/catalog", srv.apiConditionCatalogHandler)
	route(mux, "POST /encounters/conditions/add", srv.apiAddConditionHandler)
	route(mux, "POST /encounters/conditions/remove", srv.apiRemoveConditionHandler)
	route(mux, "GET /encounters/ledger", srv.apiEncounterLedgerHandler)
	route(mux, "GET /encounters/events", srv.apiEncounterEventsHandler)

	// Encounter sharing (members).
	route(mux, "GET /encounters/members", srv.apiEncounterMembersHandler)
	route(mux, "POST /encounters/members/add", srv.apiAddEncounterMemberHandler)
	route(mux, "POST /encounters/members/remove", srv.apiRemoveEncounterMemberHandler)

	// NPC templates.
	route(mux, "GET /npcs/templates", srv.apiNpcTemplatesHandler)
	route(mux, "GET /npcs/templates/facets", srv.apiNpcTemplateFacetsHandler)
	route(mux, "POST /npcs/templates/save", srv.apiSaveNpcTemplateHandler)
	route(mux, "POST /npcs/templates/delete", srv.apiDeleteNpcTemplateHandler)
	route(mux, "POST /npcs/templates/create-character", srv.apiCreateCharacterFromTemplateHandler)

	// Friends.
	route(mux, "GET /friends", srv.apiFriendsHandler)
	route(mux, "GET /friends/requests", srv.apiFriendRequestsHandler)
	route(mux, "POST /friends/request", srv.apiSendFriendRequestHandler)
	route(mux, "POST /friends/accept", srv.apiAcceptFriendHandler)
	route(mux, "POST /friends/decline", srv.apiRemoveFriendHandler)
	route(mux, "POST /friends/remove", srv.apiRemoveFriendHandler)

	// Session and per-user settings. The theme handler reads on GET and saves on
	// POST, so its pattern carries no method and it keeps its own default 405.
	route(mux, "GET /me", srv.apiMeHandler)
	route(mux, "/user/theme", srv.apiUserThemeHandler)
	route(mux, "GET /version", srv.apiVersionHandler)
	route(mux, "GET /login/discord", srv.discordLoginHandler)
	route(mux, "GET /auth/discord/callback", srv.discordCallbackHandler)
	route(mux, "POST /logout", srv.logoutHandler)

	return srv.loggingMiddleware(mux)
}
