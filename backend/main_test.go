package main

import (
	"bytes"
	"encoding/json"
	"go-initiative-tracker/dao"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// TestMain gives the package its cookie-signing secret. Handlers get their DAOs
// from a per-test *server (see newFullMock) rather than package state, so there
// is no shared database or DAO wiring to set up here.
func TestMain(m *testing.M) {
	initSessionSecret()
	os.Exit(m.Run())
}

func TestIndexHandlerRedirects(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()

	srv.indexHandler(rr, req)

	if rr.Code != http.StatusSeeOther {
		t.Errorf("indexHandler status = %d, want %d", rr.Code, http.StatusSeeOther)
	}
}

func TestApiMeHandlerLoggedOut(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	rr := httptest.NewRecorder()

	srv.apiMeHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("apiMeHandler status = %d, want %d", rr.Code, http.StatusOK)
	}
	var body struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if body.LoggedIn {
		t.Errorf("expected loggedIn=false when no cookies are present")
	}
}

func TestApiMeHandlerWrongMethod(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/me", nil)
	rr := httptest.NewRecorder()

	newRouter(srv).ServeHTTP(rr, req)

	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("apiMeHandler status = %d, want %d", rr.Code, http.StatusMethodNotAllowed)
	}
}

func TestSaveCharacterHandlerInvalidJSON(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/save-character", bytes.NewBufferString("not json"))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	srv.saveCharacterHandler(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("saveCharacterHandler status = %d, want %d", rr.Code, http.StatusBadRequest)
	}
}

func TestSaveCharacterHandlerRejectsInvalidMaxHP(t *testing.T) {
	srv := newTestServer(t)
	body, _ := json.Marshal(map[string]any{"name": "No HP", "maxHP": 0})
	req := httptest.NewRequest(http.MethodPost, "/save-character", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	srv.saveCharacterHandler(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("saveCharacterHandler status = %d, want %d", rr.Code, http.StatusBadRequest)
	}
}

func TestApiSaveEncounterHandlerRequiresName(t *testing.T) {
	srv := newTestServer(t)
	body, _ := json.Marshal(map[string]any{"Name": "   "})
	req := httptest.NewRequest(http.MethodPost, "/encounters/save", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	srv.apiSaveEncounterHandler(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("apiSaveEncounterHandler status = %d, want %d", rr.Code, http.StatusBadRequest)
	}
}

func TestApiStartCombatHandlerWrongMethod(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/encounters/combat/start", nil)
	rr := httptest.NewRecorder()

	newRouter(srv).ServeHTTP(rr, req)

	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("apiStartCombatHandler status = %d, want %d", rr.Code, http.StatusMethodNotAllowed)
	}
}

func TestGetAllCharacters(t *testing.T) {
	mockDB, mockConn, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open mock database: %v", err)
	}
	defer mockDB.Close()

	rows := sqlmock.NewRows([]string{
		"id", "name", "armor_class", "to_hit_modifier", "max_hp",
		"current_hp", "initiative", "is_active", "owner_id", "type", "npc_template_id",
	}).AddRow(1, "Test Character", 15, 2, 100, 100, 0, false, "owner1", "pc", nil)
	mockConn.ExpectQuery("SELECT id, name").WillReturnRows(rows)

	characterDAO := dao.NewCharacterDAO(mockDB)
	characters, err := characterDAO.GetAllCharacters()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(characters) != 1 || characters[0].Name != "Test Character" {
		t.Errorf("unexpected result: %+v", characters)
	}
	if err := mockConn.ExpectationsWereMet(); err != nil {
		t.Errorf("unmet sqlmock expectations: %v", err)
	}
}

func TestGetSampleCharacters(t *testing.T) {
	mockDB, mockConn, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open mock database: %v", err)
	}
	defer mockDB.Close()

	rows := sqlmock.NewRows([]string{
		"id", "name", "armor_class", "to_hit_modifier", "max_hp",
		"current_hp", "initiative", "is_active", "owner_id", "type", "npc_template_id",
	}).AddRow(1, "Goblin", 13, 2, 7, 7, 0, false, "", "npc", nil)
	// Only unowned characters are sampled for logged-out visitors.
	mockConn.ExpectQuery("SELECT id, name").
		WillReturnRows(rows)

	characterDAO := dao.NewCharacterDAO(mockDB)
	characters, err := characterDAO.GetSampleCharacters()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(characters) != 1 || characters[0].OwnerID != "" {
		t.Errorf("unexpected result: %+v", characters)
	}
	if err := mockConn.ExpectationsWereMet(); err != nil {
		t.Errorf("unmet sqlmock expectations: %v", err)
	}
}

func TestGetAllEncounters(t *testing.T) {
	mockDB, mockConn, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open mock database: %v", err)
	}
	defer mockDB.Close()

	rows := sqlmock.NewRows([]string{"id", "name", "owner_id", "description"}).
		AddRow(1, "Goblin Ambush", "dm1", "A group of goblins attack the party.")
	mockConn.ExpectQuery("SELECT id, name").WillReturnRows(rows)

	encounterDAO := dao.NewEncounterDAO(mockDB)
	encounters, err := encounterDAO.GetAllEncounters()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(encounters) != 1 || encounters[0].Name != "Goblin Ambush" {
		t.Errorf("unexpected result: %+v", encounters)
	}
	if err := mockConn.ExpectationsWereMet(); err != nil {
		t.Errorf("unmet sqlmock expectations: %v", err)
	}
}
