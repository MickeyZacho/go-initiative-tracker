package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"golang.org/x/oauth2"
)

// testSecret signs identity cookies in tests. It is never written after init, so
// any number of parallel tests can sign and verify with it.
var testSecret = []byte("test-secret")

// testConfig is the configuration every test server starts with. A test that
// needs a different frontend URL, CORS allow-list, OAuth client or secret copies
// it, changes that one field and passes it to newFullMockWithConfig /
// newTestServerWithConfig, so parallel tests never share mutable config.
var testConfig = newConfig(
	"http://frontend.test",
	false,
	&oauth2.Config{
		ClientID:    "test-client",
		RedirectURL: "http://localhost/auth/discord/callback",
		Scopes:      []string{"identify"},
		Endpoint:    discordEndpoint,
	},
	testSecret,
	"test-build",
)

// Handlers reach the database only through their *server, so two servers must be
// fully independent: what one is wired to cannot be seen by the other. This is
// the property that lets handler tests run concurrently (once they opt in with
// t.Parallel()); it fails loudly if a DAO ever creeps back into a package global.
func TestServersDoNotShareDatabaseState(t *testing.T) {
	t.Parallel()
	mockA, srvA := newFullMock(t)
	mockB, srvB := newFullMock(t)

	// Logged-out callers get the sample characters, which needs no encounter
	// access check — a single, ordered query per server.
	mockA.ExpectQuery("SELECT id, name").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "armor_class", "to_hit_modifier", "max_hp",
			"current_hp", "initiative", "is_active", "owner_id", "type", "npc_template_id",
		}).AddRow(1, "Only On A", 12, 1, 5, 5, 10, false, "", "npc", nil))
	mockB.ExpectQuery("SELECT id, name").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "armor_class", "to_hit_modifier", "max_hp",
			"current_hp", "initiative", "is_active", "owner_id", "type", "npc_template_id",
		}).AddRow(2, "Only On B", 13, 2, 6, 6, 11, false, "", "npc", nil))

	rrA, reqA := getReq("/characters")
	srvA.apiCharactersHandler(rrA, reqA)
	assertStatus(t, rrA, http.StatusOK)
	assertMet(t, mockA)

	rrB, reqB := getReq("/characters")
	srvB.apiCharactersHandler(rrB, reqB)
	assertStatus(t, rrB, http.StatusOK)
	assertMet(t, mockB)

	if bodyA, bodyB := rrA.Body.String(), rrB.Body.String(); bodyA == bodyB {
		t.Fatalf("both servers served the same rows (%s); the DAO set is shared", bodyA)
	} else if !strings.Contains(bodyA, "Only On A") || !strings.Contains(bodyB, "Only On B") {
		t.Fatalf("servers served each other's rows: A=%s B=%s", bodyA, bodyB)
	}
}

// newServer must fill every DAO field; a nil field would only show up at request
// time as a panic, so pin it here.
func TestNewServerWiresEveryDAO(t *testing.T) {
	t.Parallel()
	mockDB, m, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open mock database: %v", err)
	}
	defer mockDB.Close()

	srv := newServer(mockDB, testConfig)
	if srv.characterDAO == nil ||
		srv.encounterDAO == nil ||
		srv.encounterCharacterDAO == nil ||
		srv.encounterConditionDAO == nil ||
		srv.encounterLedgerDAO == nil ||
		srv.npcTemplateDAO == nil ||
		srv.friendshipDAO == nil {
		t.Errorf("newServer left a DAO nil: %+v", srv)
	}

	// userDAO is a value type (its zero value is not detectable), so prove it is
	// wired by using it: the query must go to this mock.
	m.ExpectQuery("SELECT theme FROM users").WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"theme"}).AddRow(`{}`))
	if _, err := srv.userDAO.GetTheme("u1"); err != nil {
		t.Fatalf("userDAO is not wired to the server's database: %v", err)
	}
	assertMet(t, m)
}
