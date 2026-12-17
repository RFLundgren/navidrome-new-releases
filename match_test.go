package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeTitle(t *testing.T) {
	cases := map[string]string{
		"OK Computer":                         "ok computer",
		"OK Computer (Collector's Edition)":   "ok computer",
		"OK Computer [2017 Remaster]":         "ok computer",
		"Kid A - Remastered 2009":             "kid a",
		"Hail to the Thief - Special Edition": "hail to the thief",
		"Simon & Garfunkel's Greatest Hits":   "simon and garfunkels greatest hits",
		"Live - At the BBC":                   "live at the bbc", // not an edition note, keep it
		"Björk: Debut":                        "björk debut",
		"(What's the Story) Morning Glory?":   "morning glory",
		"()":                                  "()",
		"Amnesiac   ":                         "amnesiac",
	}
	for in, want := range cases {
		require.Equal(t, want, normalizeTitle(in), in)
	}
}

func TestMarkOwned(t *testing.T) {
	groups := []group{
		{ID: "rg1", Title: "Pablo Honey", Type: "Album"},
		{ID: "rg2", Title: "The Bends", Type: "Album"},
		{ID: "rg3", Title: "OK Computer", Type: "Album"},
		{ID: "rg4", Title: "Kid A", Type: "Album"},
	}
	owned := []ownedAlbum{
		{Name: "The Bends (Deluxe)"},
		{Name: "OKNOTOK 1997 2017", ReleaseMBID: "rel-ok"},
		{Name: "Some Bootleg"},
	}
	unmatched := markOwnedByTitle(groups, owned)
	require.Len(t, unmatched, 2)
	require.True(t, groups[1].Owned)
	require.False(t, groups[2].Owned)
	require.True(t, markOwnedByID(groups, "rg3"))
	require.True(t, groups[2].Owned)
	require.False(t, markOwnedByID(groups, "nope"))
}

func TestTypeFilter(t *testing.T) {
	def := typeFilter{EPs: true}
	require.True(t, def.include(group{Type: "Album"}))
	require.True(t, def.include(group{Type: "EP"}))
	require.False(t, def.include(group{Type: "Single"}))
	require.False(t, def.include(group{Type: "Broadcast"}))
	require.False(t, def.include(group{Type: ""}))
	require.False(t, def.include(group{Type: "Album", Secondary: []string{"Live"}}))
	require.False(t, def.include(group{Type: "Album", Secondary: []string{"Compilation"}}))
	require.False(t, def.include(group{Type: "Album", Secondary: []string{"Soundtrack"}}))

	all := typeFilter{EPs: true, Singles: true, Live: true, Compilations: true, Other: true}
	require.True(t, all.include(group{Type: "Single"}))
	require.True(t, all.include(group{Type: "Album", Secondary: []string{"Live", "Compilation"}}))

	liveOnly := typeFilter{Live: true}
	require.True(t, liveOnly.include(group{Type: "Album", Secondary: []string{"Live"}}))
	require.False(t, liveOnly.include(group{Type: "Album", Secondary: []string{"Live", "Compilation"}}))
}
