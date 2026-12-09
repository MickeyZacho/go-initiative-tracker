package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"go-initiative-tracker/dao"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
	"golang.org/x/oauth2"
)

// newFullMock returns a server whose DAOs all share one sqlmock connection,
// plus that mock. Sharing one connection lets ordered expectations that span
// several DAOs (e.g. an access check on encounterDAO followed by a write on
// characterDAO) line up. The connection is closed when the test finishes, and
// each test gets its own server, so nothing leaks between tests.
func newFullMock(t *testing.T) (sqlmock.Sqlmock, *server) {
	t.Helper()
	return newFullMockWithConfig(t, testConfig)
}

// newFullMockWithConfig is newFullMock with a custom configuration, so a test
// can vary the frontend URL, CORS allow-list, OAuth client or cookie secret
// without touching any shared state.
func newFullMockWithConfig(t *testing.T, cfg config) (sqlmock.Sqlmock, *server) {
	t.Helper()
	mockDB, m, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open mock database: %v", err)
	}
	t.Cleanup(func() { mockDB.Close() })
	return m, newServer(mockDB, cfg)
}

// newTestServer is newFullMock for handlers that reject before reaching the
// database: the mock is still there, so an unexpected query fails the test.
func newTestServer(t *testing.T) *server {
	t.Helper()
	_, srv := newFullMock(t)
	return srv
}

// newTestServerWithConfig is newTestServer with a custom configuration.
func newTestServerWithConfig(t *testing.T, cfg config) *server {
	t.Helper()
	_, srv := newFullMockWithConfig(t, cfg)
	return srv
}

// authed attaches the signed discord_id cookie so the request is treated as
// coming from the given logged-in user.
func authed(req *http.Request, discordID string) *http.Request {
	req.AddCookie(&http.Cookie{Name: "discord_id", Value: signValue(testSecret, discordID)})
	return req
}

func getReq(path string) (*httptest.ResponseRecorder, *http.Request) {
	return httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil)
}

func assertStatus(t *testing.T, rr *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rr.Code != want {
		t.Errorf("status = %d, want %d (body: %s)", rr.Code, want, rr.Body.String())
	}
}

func assertMet(t *testing.T, m sqlmock.Sqlmock) {
	t.Helper()
	if err := m.ExpectationsWereMet(); err != nil {
		t.Errorf("unmet sqlmock expectations: %v", err)
	}
}

// --- Method guards -----------------------------------------------------------

// The verb lives in the route pattern, so the wrong method is rejected by the
// mux (with an Allow header) before any handler runs. This table walks every
// registered route once with a verb it does not accept. /user/theme is the one
// exception: it routes GET and POST to one handler and answers the rest itself.
func TestRouterRejectsWrongMethod(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	cases := []struct{ method, path string }{
		{http.MethodPost, "/"},

		{http.MethodGet, "/save-character"},
		{http.MethodGet, "/add-character-to-encounter"},
		{http.MethodGet, "/remove-character-from-encounter"},
		{http.MethodPost, "/characters"},
		{http.MethodPost, "/characters/library"},
		{http.MethodGet, "/characters/library/save"},
		{http.MethodGet, "/characters/library/delete"},
		{http.MethodPost, "/encounters"},
		{http.MethodGet, "/encounters/save"},
		{http.MethodGet, "/encounters/delete"},

		{http.MethodGet, "/encounters/combat/start"},
		{http.MethodGet, "/encounters/combat/setup"},
		{http.MethodGet, "/encounters/combat/next-turn"},
		{http.MethodGet, "/encounters/combat/set-active"},
		{http.MethodGet, "/encounters/combat/roll-npc-initiative"},
		{http.MethodGet, "/encounters/combat/death-saves"},
		{http.MethodPost, "/encounters/combat/state"},
		{http.MethodGet, "/encounters/combat/reaction"},
		{http.MethodGet, "/encounters/combat/visibility"},

		{http.MethodPost, "/encounters/conditions/catalog"},
		{http.MethodGet, "/encounters/conditions/add"},
		{http.MethodGet, "/encounters/conditions/remove"},
		{http.MethodPost, "/encounters/ledger"},
		{http.MethodPost, "/encounters/events"},

		{http.MethodPost, "/encounters/members"},
		{http.MethodGet, "/encounters/members/add"},
		{http.MethodGet, "/encounters/members/remove"},

		{http.MethodPost, "/npcs/templates"},
		{http.MethodPost, "/npcs/templates/facets"},
		{http.MethodGet, "/npcs/templates/save"},
		{http.MethodGet, "/npcs/templates/delete"},
		{http.MethodGet, "/npcs/templates/create-character"},

		{http.MethodPost, "/friends"},
		{http.MethodPost, "/friends/requests"},
		{http.MethodGet, "/friends/request"},
		{http.MethodGet, "/friends/accept"},
		{http.MethodGet, "/friends/decline"},
		{http.MethodGet, "/friends/remove"},

		{http.MethodPost, "/me"},
		{http.MethodPost, "/version"},
		{http.MethodPost, "/login/discord"},
		{http.MethodPost, "/auth/discord/callback"},
		{http.MethodGet, "/logout"},
	}

	router := newRouter(srv)
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rr := httptest.NewRecorder()

			router.ServeHTTP(rr, req)

			if rr.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d (body: %s)", rr.Code, http.StatusMethodNotAllowed, rr.Body.String())
			}
			if allow := rr.Header().Get("Allow"); allow == "" {
				t.Error("405 response is missing an Allow header")
			}
		})
	}
}

// The index redirect is registered as "GET /{$}", so it answers the root only;
// any other path is a 404 instead of being swallowed by it.
func TestRouterUnknownPathIsNotFound(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr := httptest.NewRecorder()

	newRouter(srv).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/no-such-route", nil))

	if rr.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusNotFound)
	}
}

func TestRouterServesIndexAtRoot(t *testing.T) {
	t.Parallel()
	cfg := testConfig
	cfg.frontendURL = "http://other-frontend.test"
	srv := newTestServerWithConfig(t, cfg)

	rr := httptest.NewRecorder()

	newRouter(srv).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))

	if rr.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusSeeOther)
	}
	if loc := rr.Header().Get("Location"); loc != "http://other-frontend.test" {
		t.Errorf("Location = %q, want %q", loc, "http://other-frontend.test")
	}
}

// --- Payload validation (no DB) ---------------------------------------------

func TestHandlersRejectInvalidJSON(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	cases := []struct {
		name string
		h    http.HandlerFunc
		path string
	}{
		{"save-character", srv.saveCharacterHandler, "/save-character"},
		{"add-character", srv.addCharacterToEncounterHandler, "/add-character-to-encounter"},
		{"remove-character", srv.removeCharacterFromEncounterHandler, "/remove-character-from-encounter"},
		{"encounters/save", srv.apiSaveEncounterHandler, "/encounters/save"},
		{"encounters/delete", srv.apiDeleteEncounterHandler, "/encounters/delete"},
		{"library/save", srv.apiSaveLibraryCharacterHandler, "/characters/library/save"},
		{"library/delete", srv.apiDeleteLibraryCharacterHandler, "/characters/library/delete"},
		{"combat/start", srv.apiStartCombatHandler, "/encounters/combat/start"},
		{"combat/set-active", srv.apiSetActiveHandler, "/encounters/combat/set-active"},
		{"npcs/save", srv.apiSaveNpcTemplateHandler, "/npcs/templates/save"},
		{"npcs/delete", srv.apiDeleteNpcTemplateHandler, "/npcs/templates/delete"},
		{"npcs/create-character", srv.apiCreateCharacterFromTemplateHandler, "/npcs/templates/create-character"},
		{"members/add", srv.apiAddEncounterMemberHandler, "/encounters/members/add"},
		{"members/remove", srv.apiRemoveEncounterMemberHandler, "/encounters/members/remove"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr, req := postJSON(tc.path, "not json")
			// Some handlers require a login before decoding; give them one so the
			// failure they surface is specifically the bad payload (400).
			authed(req, "u1")
			tc.h(rr, req)
			if rr.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", rr.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestSetActiveRejectsNonPositiveIDs(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/encounters/combat/set-active", `{"encounter_id":1,"character_id":0}`)
	srv.apiSetActiveHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestNextTurnRejectsMissingEncounterID(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/encounters/combat/next-turn", `{"encounter_id":0}`)
	srv.apiNextTurnHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestAddCharacterRequiresCharacterID(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/add-character-to-encounter", `{"encounter_id":1,"character_id":0}`)
	srv.addCharacterToEncounterHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestAddCharacterRequiresEncounterID(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/add-character-to-encounter", `{"encounter_id":0,"character_id":5}`)
	srv.addCharacterToEncounterHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestSaveLibraryCharacterRequiresName(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/characters/library/save", `{"Name":"  ","MaxHP":10}`)
	srv.apiSaveLibraryCharacterHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestSaveLibraryCharacterRejectsInvalidMaxHP(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/characters/library/save", `{"Name":"Rogue","MaxHP":0}`)
	srv.apiSaveLibraryCharacterHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestSaveNpcTemplateRequiresName(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/npcs/templates/save", `{"Name":"  "}`)
	srv.apiSaveNpcTemplateHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestEncounterLedgerRejectsBadEncounterID(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := getReq("/encounters/ledger?encounter_id=abc")
	srv.apiEncounterLedgerHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestEncounterMembersRejectsBadEncounterID(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := getReq("/encounters/members?encounter_id=0")
	srv.apiEncounterMembersHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestCreateCharacterFromTemplateValidation(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/npcs/templates/create-character", `{"npc_template_id":0,"encounter_id":1}`)
	srv.apiCreateCharacterFromTemplateHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)

	rr, req = postJSON("/npcs/templates/create-character", `{"npc_template_id":2,"encounter_id":0}`)
	srv.apiCreateCharacterFromTemplateHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

// --- Auth requirements (no DB) ----------------------------------------------

func TestHandlersRequireLogin(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	cases := []struct {
		name string
		h    http.HandlerFunc
		path string
		body string
	}{
		{"friends", srv.apiFriendsHandler, "/friends", ""},
		{"friends/requests", srv.apiFriendRequestsHandler, "/friends/requests", ""},
		{"friends/accept", srv.apiAcceptFriendHandler, "/friends/accept", `{"discord_id":"x"}`},
		{"friends/remove", srv.apiRemoveFriendHandler, "/friends/remove", `{"discord_id":"x"}`},
		{"encounters/delete", srv.apiDeleteEncounterHandler, "/encounters/delete", `{"id":1}`},
		{"library/delete", srv.apiDeleteLibraryCharacterHandler, "/characters/library/delete", `{"id":1}`},
		{"members/add", srv.apiAddEncounterMemberHandler, "/encounters/members/add", `{"encounter_id":1,"user_id":"f1"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var rr *httptest.ResponseRecorder
			var req *http.Request
			if tc.body == "" {
				rr, req = getReq(tc.path)
			} else {
				rr, req = postJSON(tc.path, tc.body)
			}
			tc.h(rr, req)
			if rr.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want %d", rr.Code, http.StatusUnauthorized)
			}
		})
	}
}

func TestFriendActionsRejectEmptyDiscordID(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/friends/accept", `{"discord_id":"  "}`)
	authed(req, "u1")
	srv.apiAcceptFriendHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)

	rr, req = postJSON("/friends/remove", `{"discord_id":""}`)
	authed(req, "u1")
	srv.apiRemoveFriendHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestSendFriendRequestRejectsEmptyUsername(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/friends/request", `{"username":"   "}`)
	authed(req, "u1")
	srv.apiSendFriendRequestHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

// --- Combat happy paths & access --------------------------------------------

func TestSetActiveRejectsNonOwner(t *testing.T) {
	t.Parallel()
	m, srv := newEncounterMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))

	rr, req := postJSON("/encounters/combat/set-active", `{"encounter_id":1,"character_id":7}`)
	srv.apiSetActiveHandler(rr, req)

	assertStatus(t, rr, http.StatusForbidden)
	assertMet(t, m)
}

func TestSetActiveMissingEncounterIs404(t *testing.T) {
	t.Parallel()
	m, srv := newEncounterMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(9).WillReturnError(sql.ErrNoRows)

	rr, req := postJSON("/encounters/combat/set-active", `{"encounter_id":9,"character_id":7}`)
	srv.apiSetActiveHandler(rr, req)

	assertStatus(t, rr, http.StatusNotFound)
	assertMet(t, m)
}

func TestSetActiveAllowsOwner(t *testing.T) {
	t.Parallel()
	m, srv := newEncounterMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectBegin()
	m.ExpectExec("UPDATE encounter_characters SET is_active = FALSE").WithArgs(1).
		WillReturnResult(sqlmock.NewResult(0, 3))
	m.ExpectExec("UPDATE encounter_characters SET is_active = TRUE").WithArgs(1, 7).
		WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectCommit()

	rr, req := postJSON("/encounters/combat/set-active", `{"encounter_id":1,"character_id":7}`)
	authed(req, "dm1")
	srv.apiSetActiveHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	var body struct {
		Status  string `json:"status"`
		ActiveW int    `json:"active_character_id"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != "success" || body.ActiveW != 7 {
		t.Errorf("unexpected body: %+v", body)
	}
	assertMet(t, m)
}

func TestSetActiveCharacterNotInEncounterIs404(t *testing.T) {
	t.Parallel()
	m, srv := newEncounterMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectBegin()
	m.ExpectExec("UPDATE encounter_characters SET is_active = FALSE").WithArgs(1).
		WillReturnResult(sqlmock.NewResult(0, 3))
	// The target isn't in the encounter, so the second UPDATE affects no rows.
	m.ExpectExec("UPDATE encounter_characters SET is_active = TRUE").WithArgs(1, 999).
		WillReturnResult(sqlmock.NewResult(0, 0))
	m.ExpectRollback()

	rr, req := postJSON("/encounters/combat/set-active", `{"encounter_id":1,"character_id":999}`)
	authed(req, "dm1")
	srv.apiSetActiveHandler(rr, req)

	assertStatus(t, rr, http.StatusNotFound)
	assertMet(t, m)
}

func TestSetReactionAllowsOwner(t *testing.T) {
	t.Parallel()
	m, srv := newEncounterMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("UPDATE encounter_characters SET reaction_used").WithArgs(true, 1, 7).
		WillReturnResult(sqlmock.NewResult(0, 1))

	rr, req := postJSON("/encounters/combat/reaction", `{"encounter_id":1,"character_id":7,"reaction_used":true}`)
	authed(req, "dm1")
	srv.apiSetReactionHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	var body struct {
		Status       string `json:"status"`
		ReactionUsed bool   `json:"reaction_used"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != "success" || !body.ReactionUsed {
		t.Errorf("unexpected body: %+v", body)
	}
	assertMet(t, m)
}

func TestSetReactionCharacterNotInEncounterIs404(t *testing.T) {
	t.Parallel()
	m, srv := newEncounterMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("UPDATE encounter_characters SET reaction_used").WithArgs(false, 1, 999).
		WillReturnResult(sqlmock.NewResult(0, 0))

	rr, req := postJSON("/encounters/combat/reaction", `{"encounter_id":1,"character_id":999,"reaction_used":false}`)
	authed(req, "dm1")
	srv.apiSetReactionHandler(rr, req)

	assertStatus(t, rr, http.StatusNotFound)
	assertMet(t, m)
}

func TestNextTurnAllowsOwner(t *testing.T) {
	t.Parallel()
	m, srv := newEncounterMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectBegin()
	m.ExpectQuery("SELECT ec.character_id, c.type").WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"character_id", "type", "current_hp"}).AddRow(5, "pc", 10).AddRow(2, "pc", 10).AddRow(8, "pc", 10))
	m.ExpectQuery("AND is_active = TRUE").WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(5))
	m.ExpectExec("UPDATE encounter_characters SET is_active = FALSE").WithArgs(1).
		WillReturnResult(sqlmock.NewResult(0, 3))
	m.ExpectExec("UPDATE encounter_characters SET is_active = TRUE").WithArgs(1, 2).
		WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("UPDATE encounter_character_conditions SET duration_rounds").WithArgs(1, 5).
		WillReturnResult(sqlmock.NewResult(0, 0))
	m.ExpectExec("DELETE FROM encounter_character_conditions").WithArgs(1, 5).
		WillReturnResult(sqlmock.NewResult(0, 0))
	m.ExpectCommit()

	rr, req := postJSON("/encounters/combat/next-turn", `{"encounter_id":1}`)
	authed(req, "dm1")
	srv.apiNextTurnHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestStartCombatEmptyEncounterIs400(t *testing.T) {
	t.Parallel()
	m, srv := newEncounterMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectBegin()
	// Nothing is scheduled to arrive, and the turn order comes back empty.
	m.ExpectQuery("SELECT ec.character_id, COALESCE").WithArgs(1, 1).
		WillReturnRows(sqlmock.NewRows([]string{"character_id", "initiative", "dexterity"}))
	m.ExpectQuery("SELECT ec.character_id, c.type").WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"character_id", "type", "current_hp"}))
	m.ExpectRollback()

	rr, req := postJSON("/encounters/combat/start", `{"encounter_id":1}`)
	authed(req, "dm1")
	srv.apiStartCombatHandler(rr, req)

	assertStatus(t, rr, http.StatusBadRequest)
	assertMet(t, m)
}

func TestResetCombatAllowsOwner(t *testing.T) {
	t.Parallel()
	m, srv := newEncounterMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectBegin()
	m.ExpectExec("UPDATE encounter_characters SET is_active = FALSE").WithArgs(1).
		WillReturnResult(sqlmock.NewResult(0, 4))
	m.ExpectExec("UPDATE encounters SET round = 0").WithArgs(1).
		WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectCommit()

	rr, req := postJSON("/encounters/combat/setup", `{"encounter_id":1}`)
	authed(req, "dm1")
	srv.apiResetCombatHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestCombatStateReturnsRound(t *testing.T) {
	t.Parallel()
	m, srv := newEncounterMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectQuery("SELECT round FROM encounters").WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"round"}).AddRow(4))

	rr, req := getReq("/encounters/combat/state?encounter_id=1")
	authed(req, "dm1")
	srv.apiCombatStateHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	var body struct {
		Round int `json:"round"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Round != 4 {
		t.Errorf("round = %d, want 4", body.Round)
	}
	assertMet(t, m)
}

func TestCombatStateRejectsBadEncounterID(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := getReq("/encounters/combat/state?encounter_id=abc")
	srv.apiCombatStateHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

// --- Encounters CRUD --------------------------------------------------------

func TestEncountersListLoggedOutReturnsOnlyUnowned(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	// Logged-out visitors only see owner-less encounters.
	m.ExpectQuery("owner_id IS NULL OR owner_id = ''").WillReturnRows(
		sqlmock.NewRows([]string{"id", "name", "owner_id", "description"}).
			AddRow(1, "Goblins", "", "ambush"),
	)

	rr, req := getReq("/encounters")
	srv.apiEncountersHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestSaveEncounterCreates(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("INSERT INTO encounters").WithArgs("Goblins", "", "").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(9))

	rr, req := postJSON("/encounters/save", `{"Name":"Goblins"}`)
	srv.apiSaveEncounterHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestDeleteEncounterOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectExec("DELETE FROM encounters").WithArgs(1, "dm1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	rr, req := postJSON("/encounters/delete", `{"id":1}`)
	authed(req, "dm1")
	srv.apiDeleteEncounterHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestDeleteEncounterNonOwnerForbidden(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectExec("DELETE FROM encounters").WithArgs(1, "someone").
		WillReturnResult(sqlmock.NewResult(0, 0))

	rr, req := postJSON("/encounters/delete", `{"id":1}`)
	authed(req, "someone")
	srv.apiDeleteEncounterHandler(rr, req)

	assertStatus(t, rr, http.StatusForbidden)
	assertMet(t, m)
}

// --- Characters -------------------------------------------------------------

func TestCharactersListLoggedOut(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("SELECT id, name, armor_class").WillReturnRows(
		sqlmock.NewRows([]string{
			"id", "name", "armor_class", "to_hit_modifier", "max_hp",
			"current_hp", "initiative", "is_active", "owner_id", "type", "npc_template_id",
		}),
	)

	rr, req := getReq("/characters")
	srv.apiCharactersHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestCharactersListBadEncounterID(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := getReq("/characters?encounter_id=-1")
	srv.apiCharactersHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestAddCharacterAllowsOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("INSERT INTO encounter_characters").WithArgs(1, 5, false, nil).
		WillReturnResult(sqlmock.NewResult(1, 1))

	rr, req := postJSON("/add-character-to-encounter", `{"encounter_id":1,"character_id":5}`)
	authed(req, "dm1")
	srv.addCharacterToEncounterHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestAddCharacterDuplicateConflict(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("INSERT INTO encounter_characters").WithArgs(1, 5, false, nil).
		WillReturnError(&pq.Error{Code: "23505", Message: "duplicate key value violates unique constraint"})

	rr, req := postJSON("/add-character-to-encounter", `{"encounter_id":1,"character_id":5}`)
	authed(req, "dm1")
	srv.addCharacterToEncounterHandler(rr, req)

	assertStatus(t, rr, http.StatusConflict)
	assertMet(t, m)
}

// A database failure that is not a unique violation must not masquerade as a
// conflict; the caller gets a 500.
func TestAddCharacterDatabaseErrorIs500(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("INSERT INTO encounter_characters").WithArgs(1, 5, false, nil).
		WillReturnError(errors.New("connection reset"))

	rr, req := postJSON("/add-character-to-encounter", `{"encounter_id":1,"character_id":5}`)
	authed(req, "dm1")
	srv.addCharacterToEncounterHandler(rr, req)

	assertStatus(t, rr, http.StatusInternalServerError)
	assertMet(t, m)
}

func TestRemoveCharacterAllowsOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("DELETE FROM encounter_characters").WithArgs(1, 5).
		WillReturnResult(sqlmock.NewResult(0, 1))

	rr, req := postJSON("/remove-character-from-encounter", `{"encounter_id":1,"character_id":5}`)
	authed(req, "dm1")
	srv.removeCharacterFromEncounterHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestSaveLibraryCharacterCreates(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("INSERT INTO characters").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(11))

	rr, req := postJSON("/characters/library/save", `{"Name":"Rogue","MaxHP":8}`)
	authed(req, "u1")
	srv.apiSaveLibraryCharacterHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestSaveLibraryCharacterLoggedOutRejected(t *testing.T) {
	t.Parallel()
	_, srv := newFullMock(t)

	rr, req := postJSON("/characters/library/save", `{"Name":"Rogue","MaxHP":8}`)
	srv.apiSaveLibraryCharacterHandler(rr, req)

	assertStatus(t, rr, http.StatusUnauthorized)
}

func TestSaveCharacterLoggedOutRejected(t *testing.T) {
	t.Parallel()
	_, srv := newFullMock(t)

	rr, req := postJSON("/save-character", `{"Name":"Rogue","MaxHP":8}`)
	srv.saveCharacterHandler(rr, req)

	assertStatus(t, rr, http.StatusUnauthorized)
}

func TestDeleteLibraryCharacterOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectExec("DELETE FROM characters").WithArgs(5, "u1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	rr, req := postJSON("/characters/library/delete", `{"id":5}`)
	authed(req, "u1")
	srv.apiDeleteLibraryCharacterHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestLibraryCharactersLoggedInScopesToOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("WHERE c.owner_id").WithArgs("u1").WillReturnRows(
		sqlmock.NewRows([]string{
			"id", "name", "armor_class", "to_hit_modifier", "max_hp",
			"current_hp", "initiative", "is_active", "owner_id", "type",
		}),
	)

	rr, req := getReq("/characters/library")
	authed(req, "u1")
	srv.apiLibraryCharactersHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

// --- Ledger -----------------------------------------------------------------

func TestEncounterLedgerReadAllowsOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectQuery("FROM encounter_ledger").WithArgs(1, 50).WillReturnRows(
		sqlmock.NewRows([]string{
			"id", "encounter_id", "actor_id", "actor_name", "actor_type", "target_id",
			"target_name", "action_type", "hp_change", "description", "created_at", "actor_hidden",
		}),
	)

	rr, req := getReq("/encounters/ledger?encounter_id=1")
	authed(req, "dm1")
	srv.apiEncounterLedgerHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

// The combat log is written automatically as a side effect of combat actions.
// Saving a character with reduced HP through an encounter records a damage entry
// on the ledger (a heal entry when HP goes up).
func TestSaveCharacterInEncounterLogsDamage(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	// Owner access check.
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	// Previous HP lookup for the delta.
	m.ExpectQuery("FROM encounter_characters WHERE encounter_id").WithArgs(1, 5).
		WillReturnRows(sqlmock.NewRows([]string{
			"encounter_id", "character_id", "initiative", "current_hp", "is_active", "reaction_used", "temp_hp", "death_save_successes", "death_save_failures",
		}).AddRow(1, 5, 0, 12, false, false, 0, 0, 0))
	// The character update itself.
	m.ExpectQuery("UPDATE characters c SET").
		WillReturnRows(sqlmock.NewRows([]string{"owner_id"}).AddRow("dm1"))
	m.ExpectExec("INSERT INTO encounter_characters").
		WillReturnResult(sqlmock.NewResult(1, 1))
	// The automatic damage entry: HP fell from 12 to 5 (delta -7).
	m.ExpectQuery("INSERT INTO encounter_ledger").
		WithArgs(1, 5, 0, "damage", -7, "").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "encounter_id", "actor_id", "actor_name", "actor_type", "target_id",
			"target_name", "action_type", "hp_change", "description", "created_at",
		}).AddRow(1, 1, 5, "Hero", "pc", 0, "", "damage", -7, "", "2026-07-18T00:00:00Z"))

	rr, req := postJSON("/save-character",
		`{"id":5,"name":"Hero","maxHP":12,"currentHP":5,"encounter_id":1}`)
	authed(req, "dm1")
	srv.saveCharacterHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

// --- NPC templates ----------------------------------------------------------

func TestSaveCharacterInEncounterLogsDamageThroughTempHP(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	// Before: 12 HP + 5 temp.
	m.ExpectQuery("FROM encounter_characters WHERE encounter_id").WithArgs(1, 5).
		WillReturnRows(sqlmock.NewRows([]string{
			"encounter_id", "character_id", "initiative", "current_hp", "is_active", "reaction_used", "temp_hp", "death_save_successes", "death_save_failures",
		}).AddRow(1, 5, 0, 12, false, false, 5, 0, 0))
	m.ExpectQuery("UPDATE characters c SET").
		WillReturnRows(sqlmock.NewRows([]string{"owner_id"}).AddRow("dm1"))
	m.ExpectExec("INSERT INTO encounter_characters").
		WithArgs(1, 5, 0, 10, false, 0, false, nil).
		WillReturnResult(sqlmock.NewResult(1, 1))
	// After: 10 HP + 0 temp — a 7-point hit, 5 of it soaked by temp HP.
	m.ExpectQuery("INSERT INTO encounter_ledger").
		WithArgs(1, 5, 0, "damage", -7, "").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "encounter_id", "actor_id", "actor_name", "actor_type", "target_id",
			"target_name", "action_type", "hp_change", "description", "created_at",
		}).AddRow(1, 1, 5, "Hero", "pc", 0, "", "damage", -7, "", "2026-07-18T00:00:00Z"))

	rr, req := postJSON("/save-character",
		`{"id":5,"name":"Hero","maxHP":12,"currentHP":10,"tempHP":0,"encounter_id":1}`)
	authed(req, "dm1")
	srv.saveCharacterHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestSaveCharacterInEncounterGrantingTempHPIsNotLogged(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectQuery("FROM encounter_characters WHERE encounter_id").WithArgs(1, 5).
		WillReturnRows(sqlmock.NewRows([]string{
			"encounter_id", "character_id", "initiative", "current_hp", "is_active", "reaction_used", "temp_hp", "death_save_successes", "death_save_failures",
		}).AddRow(1, 5, 0, 12, false, false, 0, 0, 0))
	m.ExpectQuery("UPDATE characters c SET").
		WillReturnRows(sqlmock.NewRows([]string{"owner_id"}).AddRow("dm1"))
	m.ExpectExec("INSERT INTO encounter_characters").
		WithArgs(1, 5, 0, 12, false, 8, false, nil).
		WillReturnResult(sqlmock.NewResult(1, 1))
	// No ledger insert expected.

	rr, req := postJSON("/save-character",
		`{"id":5,"name":"Hero","maxHP":12,"currentHP":12,"tempHP":8,"encounter_id":1}`)
	authed(req, "dm1")
	srv.saveCharacterHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestDeathSavesThirdFailureLogsDeath(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectQuery("FROM encounter_characters WHERE encounter_id").WithArgs(1, 5).
		WillReturnRows(sqlmock.NewRows([]string{
			"encounter_id", "character_id", "initiative", "current_hp", "is_active", "reaction_used", "temp_hp", "death_save_successes", "death_save_failures",
		}).AddRow(1, 5, 0, 0, false, false, 0, 1, 2))
	m.ExpectExec("UPDATE encounter_characters SET death_save_successes").WithArgs(1, 3, 1, 5).
		WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectQuery("INSERT INTO encounter_ledger").
		WithArgs(1, 5, 0, "dead", 0, "").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "encounter_id", "actor_id", "actor_name", "actor_type", "target_id",
			"target_name", "action_type", "hp_change", "description", "created_at",
		}).AddRow(1, 1, 5, "Hero", "pc", 0, "", "dead", 0, "", "2026-07-18T00:00:00Z"))

	rr, req := postJSON("/encounters/combat/death-saves", `{"encounter_id":1,"character_id":5,"successes":1,"failures":3}`)
	authed(req, "dm1")
	srv.apiSetDeathSavesHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestDeathSavesRejectsOutOfRange(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/encounters/combat/death-saves", `{"encounter_id":1,"character_id":5,"successes":4,"failures":0}`)
	srv.apiSetDeathSavesHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestNpcTemplatesList(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	// No filters: everything, app-made first, first page.
	m.ExpectQuery(`FROM npc_templates ORDER BY \(source IS NULL\) DESC, name, id LIMIT \$1 OFFSET \$2`).
		WithArgs(defaultTemplateSearchLimit, 0).
		WillReturnRows(
			sqlmock.NewRows([]string{"id", "name", "description", "base_stats", "armor_class", "max_hp", "owner_id", "source", "type", "size", "cr"}),
		)

	rr, req := getReq("/npcs/templates")
	srv.apiNpcTemplatesHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestNpcTemplatesFilters(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery(`WHERE lower\(details->>'type'\) = lower\(\$1\) AND lower\(details->>'size'\) = lower\(\$2\) `+
		`AND \(details->>'challenge_rating'\)::float8 >= \$3 AND \(details->>'challenge_rating'\)::float8 <= \$4 `+
		`AND source LIKE 'srd-%' ORDER BY \(source IS NULL\) DESC, \(details->>'challenge_rating'\)::float8, name, id LIMIT \$5 OFFSET \$6`).
		WithArgs("undead", "medium", 0.25, 2.0, 10, 20).
		WillReturnRows(
			sqlmock.NewRows([]string{"id", "name", "description", "base_stats", "armor_class", "max_hp", "owner_id", "source", "type", "size", "cr"}).
				AddRow(4, "Zombie", "", "(13,6,16,3,6,5)", 8, 15, "", "srd-5.2", "undead", "Medium", 0.25),
		)

	rr, req := getReq("/npcs/templates?type=undead&size=medium&min_cr=0.25&max_cr=2&source=srd&sort=cr&limit=10&offset=20")
	srv.apiNpcTemplatesHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	if !strings.Contains(rr.Body.String(), `"CR":0.25`) {
		t.Errorf("expected CR in response, got %s", rr.Body.String())
	}
	assertMet(t, m)
}

func TestNpcTemplatesRejectsBadSource(t *testing.T) {
	t.Parallel()
	_, srv := newFullMock(t)
	rr, req := getReq("/npcs/templates?source=everything")
	srv.apiNpcTemplatesHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

func TestNpcTemplateFacets(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery(`SELECT DISTINCT 'type'`).WillReturnRows(
		sqlmock.NewRows([]string{"kind", "v"}).AddRow("size", "large").AddRow("type", "beast").AddRow("type", "undead"),
	)
	rr, req := getReq("/npcs/templates/facets")
	srv.apiNpcTemplateFacetsHandler(rr, req)
	assertStatus(t, rr, http.StatusOK)
	if got := strings.TrimSpace(rr.Body.String()); got != `{"Types":["beast","undead"],"Sizes":["large"]}` {
		t.Errorf("unexpected facets %s", got)
	}
	assertMet(t, m)
}

func TestNpcTemplatesSearchEscapesAndCapsLimit(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery(`FROM npc_templates WHERE \(name ILIKE '%' \|\| \$1 \|\| '%' OR description ILIKE '%' \|\| \$1 \|\| '%'\) ORDER BY \(name ILIKE \$1 \|\| '%'\) DESC`).
		WithArgs(`50\% dragon`, maxTemplateSearchLimit, 0).
		WillReturnRows(
			sqlmock.NewRows([]string{"id", "name", "description", "base_stats", "armor_class", "max_hp", "owner_id", "source", "type", "size", "cr"}).
				AddRow(3, "Red Dragon", "Huge dragon", "(27,10,25,16,13,23)", 19, 256, "", "srd-5.2", "dragon", "Huge", 17.0),
		)

	rr, req := getReq("/npcs/templates?q=%2050%25%20dragon%20&limit=999")
	srv.apiNpcTemplatesHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	if !strings.Contains(rr.Body.String(), `"Source":"srd-5.2"`) {
		t.Errorf("expected Source in response, got %s", rr.Body.String())
	}
	assertMet(t, m)
}

func TestSaveNpcTemplateCreates(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("INSERT INTO npc_templates").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(3))

	rr, req := postJSON("/npcs/templates/save", `{"Name":"Orc","MaxHP":10,"ArmorClass":13}`)
	srv.apiSaveNpcTemplateHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestSaveNpcTemplateUpdatesOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectExec("UPDATE npc_templates SET").
		WillReturnResult(sqlmock.NewResult(0, 1))

	rr, req := postJSON("/npcs/templates/save", `{"id":4,"Name":"Orc","MaxHP":10}`)
	authed(req, "u1")
	srv.apiSaveNpcTemplateHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestSaveNpcTemplateUpdateNonOwnerForbidden(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	// Updating a template the caller doesn't own matches no rows -> 403.
	m.ExpectExec("UPDATE npc_templates SET").
		WillReturnResult(sqlmock.NewResult(0, 0))

	rr, req := postJSON("/npcs/templates/save", `{"id":4,"Name":"Orc","MaxHP":10}`)
	authed(req, "intruder")
	srv.apiSaveNpcTemplateHandler(rr, req)

	assertStatus(t, rr, http.StatusForbidden)
	assertMet(t, m)
}

func TestCreateCharacterFromTemplateAllowsOwner(t *testing.T) {
	// Not parallel: swaps the package-level dao.RollD20 seam.
	m, srv := newFullMock(t)
	// Access check on the encounter.
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	// Template lookup (valid composite stat_block so parsing succeeds).
	m.ExpectQuery("FROM npc_templates WHERE id").WithArgs(2).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "base_stats", "armor_class", "max_hp", "owner_id", "source", "type", "size", "cr"}).
			AddRow(2, "Goblin", "", "(8,14,10,10,8,8)", 13, 7, "dm1", "", "", "", nil))
	prevRoll := dao.RollD20
	dao.RollD20 = func() int { return 10 }
	defer func() { dao.RollD20 = prevRoll }()

	// Inside one transaction: resolve the owner, list who's already there (one
	// plain Goblin, which counts as copy 1), then create two numbered copies
	// with initiative d20 (10) + DEX 14 modifier (+2) = 12.
	m.ExpectBegin()
	m.ExpectQuery("SELECT COALESCE\\(owner_id, ''\\) FROM encounters").WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"owner_id"}).AddRow("dm1"))
	m.ExpectQuery("SELECT c.name").WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"name", "npc_template_id"}).AddRow("Goblin", 2).AddRow("Aria", 0))
	m.ExpectQuery("INSERT INTO characters").
		WithArgs("Goblin 2", 13, 0, 7, "dm1", "npc", 2).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(50))
	m.ExpectExec("INSERT INTO encounter_characters").WithArgs(1, 50, 12, 7, false, nil).
		WillReturnResult(sqlmock.NewResult(1, 1))
	m.ExpectQuery("INSERT INTO characters").
		WithArgs("Goblin 3", 13, 0, 7, "dm1", "npc", 2).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(51))
	m.ExpectExec("INSERT INTO encounter_characters").WithArgs(1, 51, 12, 7, false, nil).
		WillReturnResult(sqlmock.NewResult(1, 1))
	m.ExpectCommit()

	rr, req := postJSON("/npcs/templates/create-character", `{"npc_template_id":2,"encounter_id":1,"count":2}`)
	authed(req, "dm1")
	srv.apiCreateCharacterFromTemplateHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestCreateCharacterFromTemplateRejectsBadCount(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	for _, body := range []string{
		`{"npc_template_id":2,"encounter_id":1,"count":-1}`,
		`{"npc_template_id":2,"encounter_id":1,"count":21}`,
	} {
		rr, req := postJSON("/npcs/templates/create-character", body)
		srv.apiCreateCharacterFromTemplateHandler(rr, req)
		assertStatus(t, rr, http.StatusBadRequest)
	}
}

func TestRollNpcInitiativeAllowsOwner(t *testing.T) {
	// Not parallel: swaps the package-level dao.RollD20 seam.
	m, srv := newEncounterMock(t)
	prevRoll := dao.RollD20
	dao.RollD20 = func() int { return 15 }
	defer func() { dao.RollD20 = prevRoll }()

	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectBegin()
	m.ExpectQuery("SELECT ec.character_id").WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"character_id", "dex"}).AddRow(4, 14).AddRow(9, 8))
	// 15 + 2 (DEX 14) and 15 - 1 (DEX 8).
	m.ExpectExec("UPDATE encounter_characters SET initiative").WithArgs(17, 1, 4).
		WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("UPDATE encounter_characters SET initiative").WithArgs(14, 1, 9).
		WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectCommit()

	rr, req := postJSON("/encounters/combat/roll-npc-initiative", `{"encounter_id":1}`)
	authed(req, "dm1")
	srv.apiRollNpcInitiativeHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

// --- Friends ----------------------------------------------------------------

func TestFriendsListLoggedIn(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("other.discord_id").WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"discord_id", "username", "avatar"}))

	rr, req := getReq("/friends")
	authed(req, "u1")
	srv.apiFriendsHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestFriendRequestsListLoggedIn(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("f.requester_id").WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"discord_id", "username", "avatar"}))
	m.ExpectQuery("f.addressee_id").WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"discord_id", "username", "avatar"}))

	rr, req := getReq("/friends/requests")
	authed(req, "u1")
	srv.apiFriendRequestsHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestSendFriendRequestUnknownUserIs404(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM users WHERE username").WithArgs("ghost").
		WillReturnError(sql.ErrNoRows)

	rr, req := postJSON("/friends/request", `{"username":"ghost"}`)
	authed(req, "u1")
	srv.apiSendFriendRequestHandler(rr, req)

	assertStatus(t, rr, http.StatusNotFound)
	assertMet(t, m)
}

func TestSendFriendRequestToSelfIsRejected(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM users WHERE username").WithArgs("me").
		WillReturnRows(sqlmock.NewRows([]string{"discord_id", "username", "discriminator", "avatar"}).
			AddRow("u1", "me", "0", ""))

	rr, req := postJSON("/friends/request", `{"username":"me"}`)
	authed(req, "u1")
	srv.apiSendFriendRequestHandler(rr, req)

	assertStatus(t, rr, http.StatusBadRequest)
	assertMet(t, m)
}

func TestSendFriendRequestSucceeds(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM users WHERE username").WithArgs("friend").
		WillReturnRows(sqlmock.NewRows([]string{"discord_id", "username", "discriminator", "avatar"}).
			AddRow("u2", "friend", "0", ""))
	m.ExpectQuery("FROM friendships").WithArgs("u1", "u2").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	m.ExpectExec("INSERT INTO friendships").WithArgs("u1", "u2").
		WillReturnResult(sqlmock.NewResult(1, 1))

	rr, req := postJSON("/friends/request", `{"username":"friend"}`)
	authed(req, "u1")
	srv.apiSendFriendRequestHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestAcceptFriendSucceeds(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectExec("UPDATE friendships SET status = 'accepted'").WithArgs("u2", "u1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	rr, req := postJSON("/friends/accept", `{"discord_id":"u2"}`)
	authed(req, "u1")
	srv.apiAcceptFriendHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestAcceptFriendNoPendingIs404(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectExec("UPDATE friendships SET status = 'accepted'").WithArgs("u2", "u1").
		WillReturnResult(sqlmock.NewResult(0, 0))

	rr, req := postJSON("/friends/accept", `{"discord_id":"u2"}`)
	authed(req, "u1")
	srv.apiAcceptFriendHandler(rr, req)

	assertStatus(t, rr, http.StatusNotFound)
	assertMet(t, m)
}

func TestRemoveFriendSucceeds(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectExec("DELETE FROM friendships").WithArgs("u1", "u2").
		WillReturnResult(sqlmock.NewResult(0, 1))

	rr, req := postJSON("/friends/remove", `{"discord_id":"u2"}`)
	authed(req, "u1")
	srv.apiRemoveFriendHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

// --- Encounter members ------------------------------------------------------

func TestEncounterMembersListOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectQuery("JOIN users u").WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"discord_id", "username", "avatar"}))

	rr, req := getReq("/encounters/members?encounter_id=1")
	authed(req, "dm1")
	srv.apiEncounterMembersHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestEncounterMembersListRejectsNonOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))

	rr, req := getReq("/encounters/members?encounter_id=1")
	authed(req, "intruder")
	srv.apiEncounterMembersHandler(rr, req)

	assertStatus(t, rr, http.StatusForbidden)
	assertMet(t, m)
}

func TestAddEncounterMemberRequiresFriendship(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectQuery("status = 'accepted'").WithArgs("dm1", "stranger").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

	rr, req := postJSON("/encounters/members/add", `{"encounter_id":1,"user_id":"stranger"}`)
	authed(req, "dm1")
	srv.apiAddEncounterMemberHandler(rr, req)

	assertStatus(t, rr, http.StatusForbidden)
	assertMet(t, m)
}

func TestAddEncounterMemberSucceeds(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectQuery("status = 'accepted'").WithArgs("dm1", "friend1").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	m.ExpectExec("INSERT INTO encounter_users").WithArgs(1, "friend1").
		WillReturnResult(sqlmock.NewResult(1, 1))

	rr, req := postJSON("/encounters/members/add", `{"encounter_id":1,"user_id":"friend1"}`)
	authed(req, "dm1")
	srv.apiAddEncounterMemberHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestRemoveEncounterMemberOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("DELETE FROM encounter_users").WithArgs(1, "friend1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	rr, req := postJSON("/encounters/members/remove", `{"encounter_id":1,"user_id":"friend1"}`)
	authed(req, "dm1")
	srv.apiRemoveEncounterMemberHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

// --- Auth (login / logout) --------------------------------------------------

func TestLogoutClearsCookies(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := postJSON("/logout", "")
	srv.logoutHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	cleared := map[string]bool{}
	for _, c := range rr.Result().Cookies() {
		if c.MaxAge < 0 && c.Value == "" {
			cleared[c.Name] = true
		}
	}
	for _, name := range []string{"discord_user", "discord_id", "discord_avatar"} {
		if !cleared[name] {
			t.Errorf("expected cookie %q to be cleared", name)
		}
	}
}

// A cross-site GET must not be able to sign the user out.
func TestLogoutRejectsGET(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := getReq("/logout")
	newRouter(srv).ServeHTTP(rr, req)

	assertStatus(t, rr, http.StatusMethodNotAllowed)
	for _, c := range rr.Result().Cookies() {
		if c.MaxAge < 0 {
			t.Errorf("GET /logout cleared cookie %q; it should be rejected", c.Name)
		}
	}
}

func TestDiscordLoginRedirectsWithStateCookie(t *testing.T) {
	t.Parallel()
	cfg := testConfig
	cfg.discordOAuth = &oauth2.Config{
		ClientID:    "test-client",
		RedirectURL: "http://localhost/auth/discord/callback",
		Scopes:      []string{"identify"},
		Endpoint: oauth2.Endpoint{
			AuthURL:  "https://discord.com/api/oauth2/authorize",
			TokenURL: "https://discord.com/api/oauth2/token",
		},
	}
	srv := newTestServerWithConfig(t, cfg)

	rr, req := getReq("/login/discord")
	srv.discordLoginHandler(rr, req)

	if rr.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusTemporaryRedirect)
	}
	var stateCookie *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == "oauth_state" {
			stateCookie = c
		}
	}
	if stateCookie == nil || stateCookie.Value == "" {
		t.Fatal("expected a non-empty oauth_state cookie")
	}
	// The redirect target must carry the same state for CSRF protection.
	loc, err := url.Parse(rr.Header().Get("Location"))
	if err != nil {
		t.Fatalf("redirect location is not a valid URL: %v", err)
	}
	if got := loc.Query().Get("state"); got != stateCookie.Value {
		t.Errorf("redirect state = %q, want %q", got, stateCookie.Value)
	}
}

// --- Events -----------------------------------------------------------------

func TestEncounterEventsRejectsBadEncounterID(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := getReq("/encounters/events?encounter_id=0")
	srv.apiEncounterEventsHandler(rr, req)
	assertStatus(t, rr, http.StatusBadRequest)
}

// --- Hidden combatants -------------------------------------------------------

func TestSetVisibilityHidesForOwner(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectBegin()
	m.ExpectExec("UPDATE encounter_characters SET hidden = TRUE").WithArgs(2, 1, 5).
		WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectCommit()

	rr, req := postJSON("/encounters/combat/visibility", `{"encounter_id":1,"character_id":5,"reveal_round":2}`)
	authed(req, "dm1")
	srv.apiSetVisibilityHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestSetVisibilityRejectsRoundZero(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)

	rr, req := postJSON("/encounters/combat/visibility", `{"encounter_id":1,"character_id":5,"hidden":true,"reveal_round":0}`)
	authed(req, "dm1")
	srv.apiSetVisibilityHandler(rr, req)

	assertStatus(t, rr, http.StatusBadRequest)
	assertMet(t, m)
}

func TestSetVisibilityRejectsMember(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	expectMember(m, 1, "dm1", "player2")

	rr, req := postJSON("/encounters/combat/visibility", `{"encounter_id":1,"character_id":5,"hidden":false}`)
	authed(req, "player2")
	srv.apiSetVisibilityHandler(rr, req)

	assertStatus(t, rr, http.StatusForbidden)
}

func TestAddCharacterHiddenPassesStaging(t *testing.T) {
	t.Parallel()
	m, srv := newFullMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("INSERT INTO encounter_characters").WithArgs(1, 5, true, 3).
		WillReturnResult(sqlmock.NewResult(1, 1))

	rr, req := postJSON("/add-character-to-encounter", `{"encounter_id":1,"character_id":5,"reveal_round":3}`)
	authed(req, "dm1")
	srv.addCharacterToEncounterHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}
