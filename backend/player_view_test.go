package main

import (
	"testing"

	"go-initiative-tracker/dao"
)

// These tests pin the player-view contract that shared encounter members
// receive: coarse enemy health, no staged combatants, and no exact NPC
// damage/healing in the log. The frontend mirrors these rules in
// frontend/src/lib/playerView.ts so the DM's "Preview as player" toggle shows
// the same thing; keep the two in sync.

func TestHealthStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		current, max int
		want         string
	}{
		{"full", 10, 10, "Healthy"},
		{"one below full", 9, 10, "Wounded"},
		{"half full", 6, 10, "Wounded"},
		{"exactly half", 5, 10, "Bloodied"},
		{"below half", 4, 10, "Bloodied"},
		{"one above zero", 1, 10, "Bloodied"},
		{"zero", 0, 10, "Down"},
		{"negative", -3, 10, "Down"},
		{"no max", 4, 0, "Healthy"},
		{"no max at zero", 0, 0, "Down"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := healthStatus(tc.current, tc.max); got != tc.want {
				t.Errorf("healthStatus(%d, %d) = %q, want %q", tc.current, tc.max, got, tc.want)
			}
		})
	}
}

func TestRedactNpcsForPlayers(t *testing.T) {
	t.Parallel()
	chars := []dao.Character{
		{ID: 1, Name: "Goblin", Type: "npc", ArmorClass: 15, ToHitModifier: 4, CurrentHP: 4, MaxHP: 10, TempHP: 2, Initiative: 12},
		{ID: 2, Name: "Aria", Type: "pc", ArmorClass: 17, ToHitModifier: 6, CurrentHP: 4, MaxHP: 10, Initiative: 18},
	}

	redactNpcsForPlayers(chars)

	npc := chars[0]
	if !npc.Redacted || npc.HealthStatus != "Bloodied" {
		t.Errorf("npc redaction = Redacted:%v HealthStatus:%q, want true/Bloodied", npc.Redacted, npc.HealthStatus)
	}
	if npc.ArmorClass != 0 || npc.ToHitModifier != 0 || npc.CurrentHP != 0 || npc.MaxHP != 0 || npc.TempHP != 0 {
		t.Errorf("npc numbers not cleared: %+v", npc)
	}
	if npc.Initiative != 12 || npc.Name != "Goblin" {
		t.Errorf("npc lost non-secret fields: %+v", npc)
	}

	// PCs are party-visible: nothing changes.
	pc := chars[1]
	if pc.Redacted || pc.HealthStatus != "" || pc.ArmorClass != 17 || pc.CurrentHP != 4 {
		t.Errorf("pc was redacted: %+v", pc)
	}
}

func TestDropHiddenForPlayers(t *testing.T) {
	t.Parallel()
	reveal := 3
	chars := []dao.Character{
		{ID: 1, Name: "Visible"},
		{ID: 2, Name: "Staged", Hidden: true, RevealRound: &reveal},
		{ID: 3, Name: "Hidden PC", Type: "pc", Hidden: true},
	}

	visible := dropHiddenForPlayers(chars)

	if len(visible) != 1 || visible[0].ID != 1 {
		t.Fatalf("visible = %+v, want only id 1", visible)
	}
}

func TestRedactLedgerForPlayers(t *testing.T) {
	t.Parallel()
	entries := []dao.EncounterLedgerEntry{
		{ID: 1, ActorName: "Aria", ActorType: "pc", ActionType: "damage", HPChange: -7},
		{ID: 2, ActorName: "Goblin 1", ActorType: "npc", ActionType: "damage", HPChange: -5},
		{ID: 3, ActorName: "Goblin 1", ActorType: "npc", ActionType: "heal", HPChange: 3},
		{ID: 4, ActorName: "Ambush Drake", ActorType: "npc", ActionType: "damage", HPChange: -9, ActorHidden: true},
		{ID: 5, ActorName: "Aria", ActorType: "pc", ActionType: "condition", Description: "prone"},
	}

	kept := redactLedgerForPlayers(entries)

	if len(kept) != 4 {
		t.Fatalf("kept %d entries, want 4 (hidden actor dropped): %+v", len(kept), kept)
	}
	for _, e := range kept {
		if e.ID == 4 {
			t.Fatal("entry for a hidden actor was not dropped")
		}
	}
	// PC amounts stay; descriptions stay.
	if kept[0].HPChange != -7 || kept[0].Description != "" {
		t.Errorf("pc damage entry changed: %+v", kept[0])
	}
	if kept[3].Description != "prone" {
		t.Errorf("pc condition entry lost its description: %+v", kept[3])
	}
	// NPC damage and healing amounts are zeroed, the entries themselves remain.
	if kept[1].HPChange != 0 || kept[1].ActionType != "damage" {
		t.Errorf("npc damage entry = %+v, want hp_change 0 and action_type damage", kept[1])
	}
	if kept[2].HPChange != 0 || kept[2].ActionType != "heal" {
		t.Errorf("npc heal entry = %+v, want hp_change 0 and action_type heal", kept[2])
	}
}
