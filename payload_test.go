package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBuildPayload(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	records := []artistRecord{
		{ArtistID: "a1", Name: "Radiohead", MBID: "m1", Owned: 2, Groups: []group{
			{ID: "g1", Title: "OK Computer", Type: "Album", Date: "1997-05-21", Owned: true},
			{ID: "g2", Title: "Kid A", Type: "Album", Date: "2000-10-02"},
			{ID: "g3", Title: "Creep", Type: "Single", Date: "1992-09-21"},
			{ID: "g4", Title: "New Thing", Type: "Album", Date: "2026-12-01"},              // new, missing
			{ID: "g5", Title: "Announced", Type: "EP", Date: "2027-02-14"},                 // upcoming
			{ID: "g6", Title: "Old Year Only", Type: "Album", Date: "2026"},                // vague date: not new
			{ID: "g7", Title: "Owned New", Type: "Album", Date: "2026-11-30", Owned: true}, // new but owned
			{ID: "g8", Title: "Live at X", Type: "Album", Secondary: []string{"Live"}, Date: "2026-12-10"},
		}},
		{ArtistID: "a2", Name: "Air", MBID: "m2", Owned: 1, Groups: []group{
			{ID: "h1", Title: "Moon Safari", Type: "Album", Date: "1998", Owned: true},
			{ID: "h2", Title: "Talkie Walkie", Type: "Album", Date: "2004-01-26"},
		}},
		{ArtistID: "a3", Name: "Gone", MBID: "m3", Error: errArtistNotFound},
		{ArtistID: "a4", Name: "Broken", MBID: "m4", Error: "HTTP 500"},
		{ArtistID: "a5", Name: "Hidden", MBID: "m5", Groups: []group{{ID: "x", Title: "X", Type: "Album"}}},
	}
	noMbid := []ArtistRef{{"a9", "Zed"}, {"a8", "abba"}}
	visible := map[string]bool{"a1": true, "a2": true, "a3": true, "a4": true, "a8": true, "a9": true}
	plays := map[string]int{"a2": 50, "a1": 10}
	opt := buildOptions{Filter: typeFilter{EPs: true}, NewWindowDays: 56, Upcoming: true, WeightByPlays: true}

	p := buildPayload(records, noMbid, visible, plays, opt, now.Add(-time.Hour), now)

	require.Equal(t, 1, p.Version)
	require.Equal(t, "2026-12-18T09:00:00Z", p.ScanCompletedAt)
	titles := func(rs []NewRelease) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Title)
		}
		return out
	}
	require.Equal(t, []string{"Announced", "New Thing", "Owned New"}, titles(p.NewReleases))
	require.True(t, p.NewReleases[0].Upcoming)
	require.True(t, p.NewReleases[2].Owned)
	require.Equal(t, "https://coverartarchive.org/release-group/g5/front-250", p.NewReleases[0].CoverArtURL)

	require.Len(t, p.MissingByArtist, 2)
	require.Equal(t, "Air", p.MissingByArtist[0].ArtistName) // most played first
	require.Equal(t, 50, p.MissingByArtist[0].Plays)
	var missing []string
	for _, a := range p.MissingByArtist[1].Missing {
		missing = append(missing, a.Title)
	}
	// Oldest first; future and owned left out; singles and live filtered.
	require.Equal(t, []string{"Kid A", "Old Year Only", "New Thing"}, missing)

	require.Equal(t, []ArtistRef{{"a3", "Gone"}}, p.ArtistsNotFound)
	require.Equal(t, []ArtistRef{{"a8", "abba"}, {"a9", "Zed"}}, p.ArtistsWithoutMbid)
	require.Equal(t, Stats{ArtistsChecked: 2, ArtistsWithMissing: 2, MissingAlbums: 4, NewReleases: 3}, p.Stats)

	// Without upcoming and without weighting.
	opt.Upcoming, opt.WeightByPlays = false, false
	p = buildPayload(records, noMbid, nil, plays, opt, time.Time{}, now)
	require.Equal(t, []string{"New Thing", "Owned New"}, titles(p.NewReleases))
	require.Equal(t, "", p.ScanCompletedAt)
	require.Equal(t, "Air", p.MissingByArtist[0].ArtistName) // alphabetical now
	require.Equal(t, 0, p.MissingByArtist[0].Plays)
	require.Len(t, p.MissingByArtist, 3) // nil visible shows every artist
}

func TestParseDate(t *testing.T) {
	d, precise, ok := parseDate("2026-11")
	require.True(t, ok)
	require.True(t, precise)
	require.Equal(t, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), d)
	_, precise, ok = parseDate("2026")
	require.True(t, ok)
	require.False(t, precise)
	_, _, ok = parseDate("")
	require.False(t, ok)
}
