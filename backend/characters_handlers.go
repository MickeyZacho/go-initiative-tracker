package main

import (
	"encoding/json"
	"errors"
	"go-initiative-tracker/dao"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// fetchCharacters loads characters for the given request. When encounterID > 0 it
// returns every character in that encounter (the caller's access is verified by
// the handler beforehand, and shared-edit members must see the owner's
// characters). With no encounter it falls back to the caller's own library, or
// all characters when logged out. It holds no server-side state, so concurrent
// requests never see each other's selection.
func (srv *server) fetchCharacters(r *http.Request, encounterID int) ([]dao.Character, error) {
	if encounterID > 0 {
		return srv.characterDAO.GetCharactersByEncounterID(encounterID)
	}
	discordID := srv.getDiscordIDFromRequest(r)
	if discordID != "" {
		return srv.characterDAO.GetAllCharactersByOwner(discordID)
	}
	return srv.characterDAO.GetSampleCharacters()
}

func (srv *server) apiCharactersHandler(w http.ResponseWriter, r *http.Request) {
	encounterID := 0
	if encounterIDRaw := r.URL.Query().Get("encounter_id"); encounterIDRaw != "" {
		id, err := strconv.Atoi(encounterIDRaw)
		if err != nil || id <= 0 {
			writeJSONError(w, http.StatusBadRequest, "Invalid encounter id")
			return
		}
		encounterID = id
	}
	// When scoping to an encounter, the characters returned include the owner's,
	// so require the caller to own or be a shared-edit member of it. Logged-out
	// callers still fall through to the historical unscoped/owner-less behavior.
	role := roleOwner
	if encounterID > 0 && srv.getDiscordIDFromRequest(r) != "" {
		var ok bool
		if role, ok = srv.resolveEncounterRole(w, r, encounterID); !ok {
			return
		}
	}
	characters, err := srv.fetchCharacters(r, encounterID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to fetch characters")
		return
	}
	// Players get the player view: NPC numbers are hidden server-side.
	if role == roleMember {
		characters = dropHiddenForPlayers(characters)
		redactNpcsForPlayers(characters)
	}
	if characters == nil {
		characters = []dao.Character{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(characters)
}

func (srv *server) apiLibraryCharactersHandler(w http.ResponseWriter, r *http.Request) {
	discordID := srv.getDiscordIDFromRequest(r)
	var data []dao.Character
	var err error
	if discordID != "" {
		data, err = srv.characterDAO.GetAllCharactersByOwner(discordID)
	} else {
		data, err = srv.characterDAO.GetSampleCharacters()
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to fetch characters")
		return
	}
	if data == nil {
		data = []dao.Character{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func (srv *server) apiSaveLibraryCharacterHandler(w http.ResponseWriter, r *http.Request) {
	var char dao.Character
	if err := json.NewDecoder(r.Body).Decode(&char); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if strings.TrimSpace(char.Name) == "" {
		writeJSONError(w, http.StatusBadRequest, "Character name is required")
		return
	}
	if char.MaxHP < 1 {
		writeJSONError(w, http.StatusBadRequest, "Invalid max HP value")
		return
	}
	// Ownership is always the authenticated caller; never trust an owner_id
	// supplied in the request body. Logged-out visitors may not create or edit
	// characters — they only get a read-only sample.
	discordID := srv.getDiscordIDFromRequest(r)
	if discordID == "" {
		writeJSONError(w, http.StatusUnauthorized, "You must be signed in to save characters")
		return
	}
	char.OwnerID = discordID
	if char.ID == 0 {
		newID, err := srv.characterDAO.CreateCharacter(char)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Failed to create character")
			return
		}
		char.ID = newID
	} else {
		updated, err := srv.characterDAO.UpdateCharacterByOwner(char, discordID)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Failed to update character")
			return
		}
		if !updated {
			writeJSONError(w, http.StatusForbidden, "Character not found or not owned by you")
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"status": "success", "character": char})
}

func (srv *server) apiDeleteLibraryCharacterHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID int `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.ID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid character id")
		return
	}
	discordID := srv.getDiscordIDFromRequest(r)
	if discordID == "" {
		writeJSONError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	deleted, err := srv.characterDAO.DeleteCharacterByOwner(req.ID, discordID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to delete character")
		return
	}
	if !deleted {
		writeJSONError(w, http.StatusForbidden, "Character not found or not owned by you")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}

func (srv *server) saveCharacterHandler(w http.ResponseWriter, r *http.Request) {
	log.Printf("Saving character...")
	var payload struct {
		dao.Character
		EncounterID int `json:"encounter_id"`
		// Staging for a brand-new character added straight into the encounter.
		// Declared here (not via dao.Staging) so they shadow Character's own
		// Hidden/RevealRound rather than colliding with them.
		Hidden      bool `json:"hidden"`
		RevealRound *int `json:"reveal_round"`
	}
	err := json.NewDecoder(r.Body).Decode(&payload)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	char := payload.Character
	staging, err := dao.Staging{Hidden: payload.Hidden, RevealRound: payload.RevealRound}.Normalize()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	isNew := char.ID == 0

	if char.MaxHP < 1 {
		writeJSONError(w, http.StatusBadRequest, "Invalid max HP value")
		return
	}
	if char.CurrentHP < 0 {
		char.CurrentHP = 0
	}
	if char.CurrentHP > char.MaxHP {
		char.CurrentHP = char.MaxHP
	}
	if char.TempHP < 0 {
		char.TempHP = 0
	}
	discordID := srv.getDiscordIDFromRequest(r)

	// Saving into an encounter requires access to that encounter. The DM can
	// edit anything in it; players (members) may edit PCs but not NPCs, whose
	// stats they can't even see, and may not add creatures to the roster.
	if payload.EncounterID > 0 {
		role, ok := srv.resolveEncounterRole(w, r, payload.EncounterID)
		if !ok {
			return
		}
		if role == roleMember {
			if char.ID == 0 {
				writeJSONError(w, http.StatusForbidden, "Only the DM can add creatures to this encounter")
				return
			}
			existing, err := srv.characterDAO.GetCharacterByID(char.ID)
			if err != nil {
				if errors.Is(err, dao.ErrNotFound) {
					writeJSONError(w, http.StatusNotFound, "Character not found in this encounter")
					return
				}
				log.Printf("Error loading character: %v", err)
				writeJSONError(w, http.StatusInternalServerError, "Failed to load character")
				return
			}
			if existing.Type == "npc" {
				writeJSONError(w, http.StatusForbidden, "Only the DM can edit NPCs")
				return
			}
			char.Type = existing.Type // a player can't turn a PC into an NPC
		}
	}

	// Remember the character's HP (and temp HP) before this save so we can log
	// the change as a damage/heal entry on the combat log. Only meaningful on the
	// encounter path (previousHP stays -1 otherwise, which suppresses logging).
	previousHP, previousTemp := -1, 0

	switch {
	case char.ID == 0:
		// New character: ownership is always the authenticated caller; never
		// trust an owner_id supplied in the request body. Logged-out visitors may
		// not create characters, even inside an owner-less encounter.
		if discordID == "" {
			writeJSONError(w, http.StatusUnauthorized, "You must be signed in to create characters")
			return
		}
		char.OwnerID = discordID
		newID, err := srv.characterDAO.CreateCharacter(char)
		if err != nil {
			log.Printf("Error creating character: %v", err)
			writeJSONError(w, http.StatusInternalServerError, "Failed to create character")
			return
		}
		char.ID = newID
	case payload.EncounterID > 0:
		// Editing a character through an encounter the caller has access to.
		if prev, prevErr := srv.encounterCharacterDAO.GetByEncounterAndCharacter(payload.EncounterID, char.ID); prevErr == nil {
			previousHP, previousTemp = prev.CurrentHP, prev.TempHP
		}
		ownerID, updated, err := srv.characterDAO.UpdateCharacterInEncounter(char, payload.EncounterID)
		if err != nil {
			log.Printf("Error updating character: %v", err)
			writeJSONError(w, http.StatusInternalServerError, "Failed to update character")
			return
		}
		if !updated {
			writeJSONError(w, http.StatusNotFound, "Character not found in this encounter")
			return
		}
		char.OwnerID = ownerID
	default:
		// Library edit outside any encounter: caller must own the character.
		char.OwnerID = discordID
		updated, err := srv.characterDAO.UpdateCharacterByOwner(char, discordID)
		if err != nil {
			log.Printf("Error updating character: %v", err)
			writeJSONError(w, http.StatusInternalServerError, "Failed to update character")
			return
		}
		if !updated {
			writeJSONError(w, http.StatusForbidden, "Character not found or not owned by you")
			return
		}
	}

	if payload.EncounterID > 0 {
		encChar := dao.EncounterCharacter{
			EncounterID: payload.EncounterID,
			CharacterID: char.ID,
			Initiative:  char.Initiative,
			CurrentHP:   char.CurrentHP,
			IsActive:    char.IsActive,
			TempHP:      char.TempHP,
		}
		// Visibility is only chosen on creation; later edits go through
		// /encounters/combat/visibility (Upsert never changes it on conflict).
		if isNew {
			encChar.Staging = staging
			char.Hidden, char.RevealRound = staging.Hidden, staging.RevealRound
		}
		err = srv.encounterCharacterDAO.Upsert(encChar)
		if err != nil {
			log.Printf("Error upserting encounter character: %v", err)
			writeJSONError(w, http.StatusInternalServerError, "Failed to save encounter values")
			return
		}
		// An HP change is the raw material of the combat log. Damage is the drop
		// in total HP (temp + current), since temp HP soaks hits first; healing is
		// a rise in current HP. Granting temp HP isn't healing, and edits that
		// leave HP untouched (name, AC, initiative) produce no entry.
		if previousHP >= 0 {
			before, after := previousHP+previousTemp, char.CurrentHP+char.TempHP
			switch {
			case after < before:
				srv.logCombatEvent(dao.EncounterLedgerInsert{
					EncounterID: payload.EncounterID,
					ActorID:     char.ID,
					ActionType:  "damage",
					HPChange:    after - before,
				})
			case char.CurrentHP > previousHP:
				srv.logCombatEvent(dao.EncounterLedgerInsert{
					EncounterID: payload.EncounterID,
					ActorID:     char.ID,
					ActionType:  "heal",
					HPChange:    char.CurrentHP - previousHP,
				})
			}
		}
		events.publish(payload.EncounterID, "character")
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"status":    "success",
		"character": char,
	})
}

// Handler to add a character to the selected encounter
func (srv *server) addCharacterToEncounterHandler(w http.ResponseWriter, r *http.Request) {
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
	if req.CharacterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid character id")
		return
	}
	encounterID := req.EncounterID
	if encounterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "encounter_id is required")
		return
	}
	staging, err := req.Staging.Normalize()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The roster belongs to the DM.
	if !srv.requireEncounterOwner(w, r, encounterID) {
		return
	}
	err = srv.encounterDAO.AddCharacterToEncounter(encounterID, req.CharacterID, staging)
	if err != nil {
		if errors.Is(err, dao.ErrDuplicate) {
			writeJSONError(w, http.StatusConflict, "Character is already in this encounter")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to add character to encounter")
		return
	}
	events.publish(encounterID, "character")
	json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}

// Handler to remove a character from the selected encounter
func (srv *server) removeCharacterFromEncounterHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var req struct {
		EncounterID int `json:"encounter_id"`
		CharacterID int `json:"character_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.CharacterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid character id")
		return
	}
	encounterID := req.EncounterID
	if encounterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "encounter_id is required")
		return
	}
	// The roster belongs to the DM.
	if !srv.requireEncounterOwner(w, r, encounterID) {
		return
	}
	err := srv.encounterDAO.RemoveCharacterFromEncounter(encounterID, req.CharacterID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to remove character from encounter")
		return
	}
	events.publish(encounterID, "character")
	json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}
