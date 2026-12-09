package main

import (
	"go-initiative-tracker/dao"
	"net/http"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// newConditionMock is newFullMock under the name the condition tests use: the
// ownership check and the condition write share one mock connection.
func newConditionMock(t *testing.T) (sqlmock.Sqlmock, *server) {
	t.Helper()
	return newFullMock(t)
}

func TestAddConditionAllowsOwner(t *testing.T) {
	t.Parallel()
	m, srv := newConditionMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("INSERT INTO encounter_character_conditions").
		WithArgs(1, 5, "Poisoned", 3, nil, "").
		WillReturnResult(sqlmock.NewResult(1, 1))

	rr, req := postJSON("/encounters/conditions/add",
		`{"encounter_id":1,"character_id":5,"condition":"Poisoned","duration_rounds":3}`)
	authed(req, "dm1")
	srv.apiAddConditionHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestAddConditionRejectsUnknownCondition(t *testing.T) {
	t.Parallel()
	// Validation happens before any DB access, so no mock expectations are set.
	m, srv := newConditionMock(t)

	rr, req := postJSON("/encounters/conditions/add",
		`{"encounter_id":1,"character_id":5,"condition":"Sleepy"}`)
	authed(req, "dm1")
	srv.apiAddConditionHandler(rr, req)

	assertStatus(t, rr, http.StatusBadRequest)
	assertMet(t, m)
}

func TestAddConditionRejectsNonPositiveDuration(t *testing.T) {
	t.Parallel()
	m, srv := newConditionMock(t)

	rr, req := postJSON("/encounters/conditions/add",
		`{"encounter_id":1,"character_id":5,"condition":"Poisoned","duration_rounds":0}`)
	authed(req, "dm1")
	srv.apiAddConditionHandler(rr, req)

	assertStatus(t, rr, http.StatusBadRequest)
	assertMet(t, m)
}

func TestAddConditionRejectsNonOwner(t *testing.T) {
	t.Parallel()
	m, srv := newConditionMock(t)
	// Encounter owned by dm1; caller is logged out, so access is denied and no
	// condition is written.
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))

	rr, req := postJSON("/encounters/conditions/add",
		`{"encounter_id":1,"character_id":5,"condition":"Poisoned"}`)
	srv.apiAddConditionHandler(rr, req)

	assertStatus(t, rr, http.StatusForbidden)
	assertMet(t, m)
}

func TestAddExhaustionStoresLevel(t *testing.T) {
	t.Parallel()
	m, srv := newConditionMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("INSERT INTO encounter_character_conditions").
		WithArgs(1, 5, "Exhaustion", nil, 3, "").
		WillReturnResult(sqlmock.NewResult(1, 1))

	rr, req := postJSON("/encounters/conditions/add",
		`{"encounter_id":1,"character_id":5,"condition":"Exhaustion","level":3}`)
	authed(req, "dm1")
	srv.apiAddConditionHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestAddExhaustionRequiresLevel(t *testing.T) {
	t.Parallel()
	m, srv := newConditionMock(t)

	rr, req := postJSON("/encounters/conditions/add",
		`{"encounter_id":1,"character_id":5,"condition":"Exhaustion"}`)
	authed(req, "dm1")
	srv.apiAddConditionHandler(rr, req)

	assertStatus(t, rr, http.StatusBadRequest)
	assertMet(t, m)
}

func TestAddExhaustionRejectsOutOfRangeLevel(t *testing.T) {
	t.Parallel()
	m, srv := newConditionMock(t)

	for _, body := range []string{
		`{"encounter_id":1,"character_id":5,"condition":"Exhaustion","level":0}`,
		`{"encounter_id":1,"character_id":5,"condition":"Exhaustion","level":7}`,
	} {
		rr, req := postJSON("/encounters/conditions/add", body)
		authed(req, "dm1")
		srv.apiAddConditionHandler(rr, req)
		assertStatus(t, rr, http.StatusBadRequest)
	}
	assertMet(t, m)
}

// A level on a binary condition is rejected rather than silently dropped, so the
// UI can never render something like "Prone 4".
func TestAddConditionRejectsLevelOnBinaryCondition(t *testing.T) {
	t.Parallel()
	m, srv := newConditionMock(t)

	rr, req := postJSON("/encounters/conditions/add",
		`{"encounter_id":1,"character_id":5,"condition":"Prone","level":2}`)
	authed(req, "dm1")
	srv.apiAddConditionHandler(rr, req)

	assertStatus(t, rr, http.StatusBadRequest)
	assertMet(t, m)
}

func TestRemoveConditionAllowsOwner(t *testing.T) {
	t.Parallel()
	m, srv := newConditionMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("DELETE FROM encounter_character_conditions").
		WithArgs(11, 1).WillReturnResult(sqlmock.NewResult(0, 1))

	rr, req := postJSON("/encounters/conditions/remove",
		`{"encounter_id":1,"condition_id":11}`)
	authed(req, "dm1")
	srv.apiRemoveConditionHandler(rr, req)

	assertStatus(t, rr, http.StatusOK)
	assertMet(t, m)
}

func TestRemoveConditionNotFound(t *testing.T) {
	t.Parallel()
	m, srv := newConditionMock(t)
	m.ExpectQuery("FROM encounters WHERE id").WithArgs(1).
		WillReturnRows(encounterRow(1, "dm1"))
	m.ExpectExec("DELETE FROM encounter_character_conditions").
		WithArgs(99, 1).WillReturnResult(sqlmock.NewResult(0, 0))

	rr, req := postJSON("/encounters/conditions/remove",
		`{"encounter_id":1,"condition_id":99}`)
	authed(req, "dm1")
	srv.apiRemoveConditionHandler(rr, req)

	assertStatus(t, rr, http.StatusNotFound)
	assertMet(t, m)
}

func TestConditionCatalogReturnsList(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)
	rr, req := getReq("/encounters/conditions/catalog")
	srv.apiConditionCatalogHandler(rr, req)
	assertStatus(t, rr, http.StatusOK)
	if len(dao.ValidConditions) == 0 {
		t.Fatal("expected a non-empty condition catalog")
	}
}
