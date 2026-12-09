package main

import (
	"database/sql"

	"go-initiative-tracker/dao"
)

// server carries every DAO a handler may need. Handlers are methods on it and
// reach the database only through these interfaces, so:
//
//   - there is no package-level mutable state holding per-request dependencies
//     (a test can build its own server against a fresh sqlmock and run handlers
//     concurrently without racing on globals);
//   - wiring is explicit — newServer is the single place that maps a *sql.DB
//     onto the DAO set.
//
// Production builds one server at startup (see main); tests build one per test.
type server struct {
	characterDAO          dao.CharacterDAO
	encounterDAO          dao.EncounterDAO
	encounterCharacterDAO dao.EncounterCharacterDAO
	encounterConditionDAO dao.EncounterConditionDAO
	encounterLedgerDAO    dao.EncounterLedgerDAO
	npcTemplateDAO        dao.NpcTemplateDAO
	friendshipDAO         dao.FriendshipDAO
	userDAO               dao.UserDAO
}

// newServer wires the DAO set onto db. It runs no queries, so it is also the
// constructor tests use with a mock connection.
func newServer(db *sql.DB) *server {
	return &server{
		characterDAO:          dao.NewCharacterDAO(db),
		encounterDAO:          dao.NewEncounterDAO(db),
		encounterCharacterDAO: dao.NewEncounterCharacterDAO(db),
		encounterConditionDAO: dao.NewEncounterConditionDAO(db),
		encounterLedgerDAO:    dao.NewEncounterLedgerDAO(db),
		npcTemplateDAO:        dao.NewNpcTemplateDAO(db),
		friendshipDAO:         dao.NewFriendshipDAO(db),
		userDAO:               dao.NewUserDAO(db),
	}
}
