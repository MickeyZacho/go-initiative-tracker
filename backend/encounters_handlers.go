package main

import (
	"encoding/json"
	"go-initiative-tracker/dao"
	"net/http"
	"strconv"
	"strings"
)

func (srv *server) apiEncountersHandler(w http.ResponseWriter, r *http.Request) {
	discordID := srv.getDiscordIDFromRequest(r)
	var data []dao.Encounter
	var err error
	if discordID != "" {
		// Include encounters the user owns and any they are a shared-edit member of.
		data, err = srv.encounterDAO.GetAccessibleEncounters(discordID)
	} else {
		// Logged-out visitors only see public (owner-less) encounters.
		data, err = srv.encounterDAO.GetUnownedEncounters()
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to fetch encounters")
		return
	}
	if data == nil {
		data = []dao.Encounter{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func (srv *server) apiSaveEncounterHandler(w http.ResponseWriter, r *http.Request) {
	var enc dao.Encounter
	if err := json.NewDecoder(r.Body).Decode(&enc); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if strings.TrimSpace(enc.Name) == "" {
		writeJSONError(w, http.StatusBadRequest, "Encounter name is required")
		return
	}
	if enc.OwnerID == "" {
		enc.OwnerID = srv.getDiscordIDFromRequest(r)
	}
	newID, err := srv.encounterDAO.CreateEncounter(enc)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to create encounter")
		return
	}
	enc.ID = newID
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"status": "success", "encounter": enc})
}

func (srv *server) apiDeleteEncounterHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID int `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.ID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid encounter id")
		return
	}
	discordID := srv.getDiscordIDFromRequest(r)
	if discordID == "" {
		writeJSONError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	deleted, err := srv.encounterDAO.DeleteEncounterByOwner(req.ID, discordID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to delete encounter")
		return
	}
	if !deleted {
		writeJSONError(w, http.StatusForbidden, "Encounter not found or not owned by you")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}

func (srv *server) apiEncounterLedgerHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	encounterIDRaw := r.URL.Query().Get("encounter_id")
	encounterID, err := strconv.Atoi(encounterIDRaw)
	if err != nil || encounterID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid encounter id")
		return
	}
	role, ok := srv.resolveEncounterRole(w, r, encounterID)
	if !ok {
		return
	}

	entries, err := srv.encounterLedgerDAO.ListByEncounterID(encounterID, 50)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to load encounter log")
		return
	}
	if role == roleMember {
		entries = redactLedgerForPlayers(entries)
	}

	json.NewEncoder(w).Encode(map[string]any{"status": "success", "entries": entries})
}
