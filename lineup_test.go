package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestMergeStints(t *testing.T) {
	got := mergeStints([]member{
		{Name: "Emppu", MBID: "e", Roles: []string{"bass guitar"}, Begin: "1996", End: "1997", Ended: true},
		{Name: "Emppu", MBID: "e", Roles: []string{"guitar"}, Begin: "1996"},
		{Name: "Ronald", MBID: "r", Roles: []string{"guitar"}, Begin: "2006", End: "2009", Ended: true},
		{Name: "Ronald", MBID: "r", Roles: []string{"background vocals", "guitar"}, Begin: "2006", End: "2009", Ended: true},
		{Name: "Back Again", MBID: "b", Begin: "2010", End: "2015-03", Ended: true},
		{Name: "Back Again", MBID: "b", Begin: "2025-06-01"},
		{Name: "Switched", MBID: "s", Begin: "2010", End: "2026-05-31", Ended: true},
		{Name: "Switched", MBID: "s", Begin: "2026-06-01"},
	})
	require.Len(t, got, 5)
	require.Equal(t, member{Name: "Emppu", MBID: "e", Roles: []string{"bass guitar", "guitar"}, Begin: "1996"}, got[0])
	require.Equal(t, []string{"guitar", "background vocals"}, got[1].Roles)
	require.Equal(t, "2009", got[1].End)
	require.Equal(t, "2015-03", got[2].End)
	require.Equal(t, "2025-06-01", got[3].Begin)
	require.False(t, got[4].Ended) // changed instrument, never left
}

func TestRecentChanges(t *testing.T) {
	since := time.Date(2024, 12, 18, 0, 0, 0, 0, time.UTC)
	b := bandInfo{Type: "Group", Begin: "2008", Members: []member{
		{Name: "Old", Begin: "2008", End: "2012", Ended: true},
		{Name: "Leaver", Roles: []string{"lead vocals"}, Begin: "2012", End: "2025-12-15", Ended: true},
		{Name: "Joiner", Begin: "2025-12-16"},
		{Name: "Year Only", Begin: "2010", End: "2024", Ended: true}, // may have been late 2024
		{Name: "Undated", Ended: true},
		{Name: "Stays"},
	}}
	got := b.recentChanges(since)
	require.Equal(t, []LineupChange{
		{Kind: "joined", Date: "2025-12-16", Name: "Joiner"},
		{Kind: "left", Date: "2025-12-15", Name: "Leaver", Roles: []string{"lead vocals"}},
		{Kind: "left", Date: "2024", Name: "Year Only"},
	}, got)
	require.Equal(t, []LineupMember{{Name: "Joiner", Since: "2025-12-16"}, {Name: "Stays"}}, b.current())

	// A new band: nobody "joined". A finished one: one line, and nobody is current.
	young := bandInfo{Begin: "2025", Members: []member{{Name: "Founder", Begin: "2025-02"}, {Name: "Later", Begin: "2026"}}}
	require.Equal(t, []LineupChange{{Kind: "joined", Date: "2026", Name: "Later"}}, young.recentChanges(since))
	over := bandInfo{Begin: "1990", End: "2026-03", Members: []member{{Name: "A", Begin: "1990", End: "2026", Ended: true}, {Name: "B", Begin: "1990"}}}
	require.Equal(t, []LineupChange{{Kind: "disbanded", Date: "2026-03"}}, over.recentChanges(since))
	require.Empty(t, over.current())
}

func TestYearOnlyAnnouncementIsUpcoming(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	recs := []artistRecord{{ArtistID: "a", Name: "A", Groups: []group{
		{ID: "1", Title: "Next Year", Type: "Album", Date: "2027"}, {ID: "2", Title: "This Year", Type: "Album", Date: "2026"}}}}
	p := buildPayload(recs, nil, nil, nil, buildOptions{NewWindowDays: 56, Upcoming: true}, now, now)
	require.Len(t, p.NewReleases, 1)
	require.Equal(t, "Next Year", p.NewReleases[0].Title)
	require.True(t, p.NewReleases[0].Upcoming)
}

func TestLineupsInScan(t *testing.T) {
	f := newFakeServer(t)
	_, err := startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	p := f.payload(t, "admin")
	require.Len(t, p.Lineups, 1)
	require.Equal(t, "a1", p.Lineups[0].ArtistID)
	require.Equal(t, []LineupChange{{Kind: "joined", Date: "2026-11-02", Name: "New Drummer", Roles: []string{"drums"}}}, p.Lineups[0].Changes)
	require.Len(t, p.Lineups[0].Current, 2)
	require.Equal(t, 1, p.Stats.LineupChanges)

	// A failed lineup lookup keeps last week's lineup and still refreshes the releases.
	f.bandDown = true
	_, err = startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	require.Len(t, f.payload(t, "admin").Lineups, 1)
	require.Len(t, f.payload(t, "admin").MissingByArtist, 1)
	f.bandDown = false

	// Switched off: nothing is shown or asked for.
	f.config["includeLineups"] = "false"
	calls := len(f.mbCalls)
	_, err = startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	require.Empty(t, f.payload(t, "admin").Lineups)
	require.Equal(t, 3, len(f.mbCalls)-calls)
}

func TestSoloArtistsAreAskedOnce(t *testing.T) {
	f := newFakeServer(t)
	f.band = `{"type":"Person","life-span":{"begin":"1969"},"relations":[
		{"type":"member of band","direction":"forward","begin":"2026-01","artist":{"id":"x","name":"Some Band"}}]}`
	_, err := startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	require.Empty(t, f.payload(t, "admin").Lineups)
	calls := len(f.mbCalls)
	_, err = startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	require.Equal(t, 3, len(f.mbCalls)-calls)
}

// Updating from 0.1.0 keeps what was stored, and scans once to fetch the lineups.
func TestUpdateFrom010(t *testing.T) {
	f := newFakeServer(t)
	f.config["includeLineups"] = "false"
	_, err := startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	require.NotContains(t, string(f.kv[keyScan]), "lineups") // what 0.1.0 stored
	require.NotContains(t, string(f.kv[keyArtistPref+"a1"]), `"b":`)
	delete(f.config, "includeLineups")

	expectNext := func(what string) {
		host.SchedulerMock.ExpectedCalls = nil
		host.SchedulerMock.On("ScheduleRecurring", mock.Anything, mock.Anything, mock.Anything).Return("", nil)
		host.SchedulerMock.On("ScheduleOneTime", int32(20), what, oneTimeID).Return("", nil).Once()
		require.NoError(t, (&plugin{}).OnInit())
		host.SchedulerMock.AssertExpectations(t)
	}
	expectNext("scan")
	var rec artistRecord
	require.NoError(t, json.Unmarshal(f.kv[keyArtistPref+"a1"], &rec))
	require.NotEmpty(t, rec.Groups)

	_, err = startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	require.Len(t, f.payload(t, "admin").Lineups, 1)
	expectNext("publish")
}
