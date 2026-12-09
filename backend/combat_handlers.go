package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go-initiative-tracker/dao"
	"net/http"
	"strconv"
)

func encounterIDFromRequest(r *http.Request) (int, error) {
	var req struct {
		EncounterID int `json:"encounter_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return 0, err
	}
	if req.EncounterID <= 0 {
		return 0, fmt.Errorf("invalid encounter id")
	}
	return req.EncounterID, nil
}

func (srv *server) apiStartCombatHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	encounterID, err := encounterIDFromRequest(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	// Starting the fight is the DM's call; players can only end their turn.
	if !srv.requireEncounterOwner(w, r, encounterID) {
		return
	}

	activeCharacterID, err := srv.encounterCharacterDAO.StartCombat(encounterID)
	if err != nil {
		if errors.Is(err, dao.ErrNoCombatants) {
			writeJSONError(w, http.StatusBadRequest, "Encounter has no characters")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to start combat")
		return
	}

	srv.logCombatEvent(dao.EncounterLedgerInsert{EncounterID: encounterID, ActorID: activeCharacterID, ActionType: "turn"})
	events.publish(encounterID, "combat")
	json.NewEncoder(w).Encode(map[string]any{"status": "success", "active_character_id": activeCharacterID})
}

func (srv *server) apiSetActiveHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var req struct {
		EncounterID int `json:"encounter_id"`
		CharacterID int `json:"character_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.EncounterID <= 0 || req.CharacterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid encounter or character id")
		return
	}
	// Handing the turn to an arbitrary creature is a DM override.
	if !srv.requireEncounterOwner(w, r, req.EncounterID) {
		return
	}

	if err := srv.encounterCharacterDAO.SetActiveCharacter(req.EncounterID, req.CharacterID); err != nil {
		if errors.Is(err, dao.ErrNotInEncounter) {
			writeJSONError(w, http.StatusNotFound, "Character not in encounter")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to set active character")
		return
	}

	events.publish(req.EncounterID, "combat")
	json.NewEncoder(w).Encode(map[string]any{"status": "success", "active_character_id": req.CharacterID})
}

// apiSetReactionHandler toggles whether a character has spent its reaction this
// round. Access mirrors the other combat endpoints; a change publishes a "combat"
// event so every viewer live-refreshes. The turn-advance logic clears the flag on
// its own when a creature's turn begins, so this only covers the manual toggle.
func (srv *server) apiSetReactionHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var req struct {
		EncounterID  int  `json:"encounter_id"`
		CharacterID  int  `json:"character_id"`
		ReactionUsed bool `json:"reaction_used"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.EncounterID <= 0 || req.CharacterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid encounter or character id")
		return
	}
	if !srv.requireEncounterAccess(w, r, req.EncounterID) {
		return
	}

	if err := srv.encounterCharacterDAO.SetReactionUsed(req.EncounterID, req.CharacterID, req.ReactionUsed); err != nil {
		if errors.Is(err, dao.ErrNotInEncounter) {
			writeJSONError(w, http.StatusNotFound, "Character not in encounter")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to update reaction")
		return
	}

	// Only spending a reaction is worth a log line; restoring it (a correction)
	// is not an in-fiction event.
	if req.ReactionUsed {
		srv.logCombatEvent(dao.EncounterLedgerInsert{EncounterID: req.EncounterID, ActorID: req.CharacterID, ActionType: "reaction"})
	}
	events.publish(req.EncounterID, "combat")
	json.NewEncoder(w).Encode(map[string]any{"status": "success", "reaction_used": req.ReactionUsed})
}

// apiSetVisibilityHandler hides a combatant (optionally scheduling the round it
// arrives in) or reveals it now. Hidden combatants are invisible to players and
// skip their turns. DM only.
// POST /encounters/combat/visibility { encounter_id, character_id, hidden, reveal_round }
func (srv *server) apiSetVisibilityHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var req struct {
		EncounterID int `json:"encounter_id"`
		CharacterID int `json:"character_id"`
		dao.Staging
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.EncounterID <= 0 || req.CharacterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid encounter or character id")
		return
	}
	staging, err := req.Staging.Normalize()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !srv.requireEncounterOwner(w, r, req.EncounterID) {
		return
	}

	if err := srv.encounterCharacterDAO.SetVisibility(req.EncounterID, req.CharacterID, staging); err != nil {
		if errors.Is(err, dao.ErrNotInEncounter) {
			writeJSONError(w, http.StatusNotFound, "Character is not a hidden combatant in this encounter")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to update visibility")
		return
	}

	events.publish(req.EncounterID, "combat")
	json.NewEncoder(w).Encode(map[string]any{"status": "success", "hidden": staging.Hidden, "reveal_round": staging.RevealRound})
}

func (srv *server) apiResetCombatHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	encounterID, err := encounterIDFromRequest(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	// Ending the fight is the DM's call.
	if !srv.requireEncounterOwner(w, r, encounterID) {
		return
	}

	if err := srv.encounterCharacterDAO.ResetCombat(encounterID); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to reset combat")
		return
	}

	events.publish(encounterID, "combat")
	json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}

func (srv *server) apiNextTurnHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	encounterID, err := encounterIDFromRequest(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if !srv.requireEncounterAccess(w, r, encounterID) {
		return
	}

	activeCharacterID, err := srv.encounterCharacterDAO.AdvanceTurn(encounterID)
	if err != nil {
		if errors.Is(err, dao.ErrNoCombatants) {
			writeJSONError(w, http.StatusBadRequest, "Encounter has no characters")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to advance turn")
		return
	}

	srv.logCombatEvent(dao.EncounterLedgerInsert{EncounterID: encounterID, ActorID: activeCharacterID, ActionType: "turn"})
	events.publish(encounterID, "combat")
	json.NewEncoder(w).Encode(map[string]any{"status": "success", "active_character_id": activeCharacterID})
}

// apiCombatStateHandler returns the encounter-level combat state that isn't
// carried on the character rows — currently the round (0 = not started).
// GET /encounters/combat/state?encounter_id=N
func (srv *server) apiCombatStateHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	encounterID, err := strconv.Atoi(r.URL.Query().Get("encounter_id"))
	if err != nil || encounterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid encounter id")
		return
	}
	if !srv.requireEncounterAccess(w, r, encounterID) {
		return
	}
	round, err := srv.encounterCharacterDAO.GetRound(encounterID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to load combat state")
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"status": "success", "round": round})
}

// apiRollNpcInitiativeHandler rolls initiative for every NPC in the encounter
// (d20 + DEX modifier from its template), so the DM only types the players'
// rolls. POST /encounters/combat/roll-npc-initiative { encounter_id }
func (srv *server) apiRollNpcInitiativeHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	encounterID, err := encounterIDFromRequest(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	// NPC initiative is the DM's roll.
	if !srv.requireEncounterOwner(w, r, encounterID) {
		return
	}
	rolled, err := srv.encounterCharacterDAO.RollNpcInitiative(encounterID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to roll initiative")
		return
	}
	events.publish(encounterID, "combat")
	json.NewEncoder(w).Encode(map[string]any{"status": "success", "rolled": rolled})
}

// apiSetDeathSavesHandler records a downed PC's death saving throws.
// POST /encounters/combat/death-saves { encounter_id, character_id, successes, failures }
// Reaching three successes logs "stable", three failures logs "dead". The
// counters reset on their own once the character is healed above 0 HP.
func (srv *server) apiSetDeathSavesHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var req struct {
		EncounterID int `json:"encounter_id"`
		CharacterID int `json:"character_id"`
		Successes   int `json:"successes"`
		Failures    int `json:"failures"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.EncounterID <= 0 || req.CharacterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid encounter or character id")
		return
	}
	if req.Successes < 0 || req.Successes > 3 || req.Failures < 0 || req.Failures > 3 {
		writeJSONError(w, http.StatusBadRequest, "Death saves must be between 0 and 3")
		return
	}
	if !srv.requireEncounterAccess(w, r, req.EncounterID) {
		return
	}
	prev, err := srv.encounterCharacterDAO.GetByEncounterAndCharacter(req.EncounterID, req.CharacterID)
	if err != nil {
		if errors.Is(err, dao.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Character not in encounter")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to load death saves")
		return
	}
	if err := srv.encounterCharacterDAO.SetDeathSaves(req.EncounterID, req.CharacterID, req.Successes, req.Failures); err != nil {
		if errors.Is(err, dao.ErrNotInEncounter) {
			writeJSONError(w, http.StatusNotFound, "Character not in encounter")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to update death saves")
		return
	}

	switch {
	case req.Failures == 3 && prev.DeathSaveFailures < 3:
		srv.logCombatEvent(dao.EncounterLedgerInsert{EncounterID: req.EncounterID, ActorID: req.CharacterID, ActionType: "dead"})
	case req.Successes == 3 && prev.DeathSaveSuccesses < 3:
		srv.logCombatEvent(dao.EncounterLedgerInsert{EncounterID: req.EncounterID, ActorID: req.CharacterID, ActionType: "stable"})
	}
	events.publish(req.EncounterID, "combat")
	json.NewEncoder(w).Encode(map[string]any{"status": "success"})
}
