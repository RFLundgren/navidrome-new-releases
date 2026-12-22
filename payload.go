package main

import (
	"sort"
	"strings"
	"time"
)

const payloadVersion = 1

// artistRecord is what one scan task stores for one library artist.
type artistRecord struct {
	ArtistID  string  `json:"a"`
	Name      string  `json:"n"`
	MBID      string  `json:"m"`
	Owned     int     `json:"c"` // albums in the library credited to the artist
	Groups    []group `json:"g,omitempty"`
	Error     string  `json:"e,omitempty"`
	CheckedAt int64   `json:"at"`

	Band *bandInfo `json:"b,omitempty"` // nil when lineups are off or were never fetched
}

// Payload is the JSON written to each user's Releases-Data playlist comment.
// The README documents it for client apps.
type Payload struct {
	Version            int             `json:"version"`
	GeneratedAt        string          `json:"generatedAt"`
	ScanCompletedAt    string          `json:"scanCompletedAt"`
	NewWindowDays      int             `json:"newWindowDays"`
	NewReleases        []NewRelease    `json:"newReleases"`
	MissingByArtist    []ArtistMissing `json:"missingByArtist"`
	Lineups            []ArtistLineup  `json:"lineups,omitempty"`
	ArtistsWithoutMbid []ArtistRef     `json:"artistsWithoutMbid"`
	ArtistsNotFound    []ArtistRef     `json:"artistsNotFound"`
	Stats              Stats           `json:"stats"`
}

type Album struct {
	ReleaseGroupMbid string   `json:"releaseGroupMbid"`
	Title            string   `json:"title"`
	Type             string   `json:"type"`
	SecondaryTypes   []string `json:"secondaryTypes,omitempty"`
	ReleaseDate      string   `json:"releaseDate,omitempty"`
	CoverArtURL      string   `json:"coverArtUrl"`
	MusicBrainzURL   string   `json:"musicBrainzUrl"`
}

type NewRelease struct {
	ArtistID   string `json:"artistId"`
	ArtistName string `json:"artistName"`
	ArtistMbid string `json:"artistMbid"`
	Album
	Upcoming bool `json:"upcoming,omitempty"`
	Owned    bool `json:"owned,omitempty"`
	Plays    int  `json:"artistPlays,omitempty"`
}

type ArtistMissing struct {
	ArtistID        string  `json:"artistId"`
	ArtistName      string  `json:"artistName"`
	ArtistMbid      string  `json:"artistMbid"`
	OwnedAlbumCount int     `json:"ownedAlbumCount"`
	Plays           int     `json:"artistPlays,omitempty"`
	Missing         []Album `json:"missing"`
}

type ArtistRef struct {
	ArtistID   string `json:"artistId"`
	ArtistName string `json:"artistName"`
}

type Stats struct {
	ArtistsChecked     int `json:"artistsChecked"`
	ArtistsWithMissing int `json:"artistsWithMissing"`
	MissingAlbums      int `json:"missingAlbums"`
	NewReleases        int `json:"newReleases"`
	LineupChanges      int `json:"lineupChanges,omitempty"`
}

// buildOptions are the settings that shape a payload; none of them need a rescan.
type buildOptions struct {
	Filter        typeFilter
	NewWindowDays int
	Upcoming      bool
	WeightByPlays bool
	Lineups       bool
	LineupMonths  int // how far back lineup changes go
}

func toAlbum(g group) Album {
	return Album{
		ReleaseGroupMbid: g.ID,
		Title:            g.Title,
		Type:             g.Type,
		SecondaryTypes:   g.Secondary,
		ReleaseDate:      g.Date,
		CoverArtURL:      "https://coverartarchive.org/release-group/" + g.ID + "/front-250",
		MusicBrainzURL:   "https://musicbrainz.org/release-group/" + g.ID,
	}
}

// parseDate reads a MusicBrainz date. Year-only dates are too vague to call new, so they
// report precise=false; a YYYY-MM date counts as the first of the month.
func parseDate(s string) (t time.Time, precise bool, ok bool) {
	switch len(s) {
	case 10:
		t, err := time.Parse("2006-01-02", s)
		return t, true, err == nil
	case 7:
		t, err := time.Parse("2006-01", s)
		return t, true, err == nil
	case 4:
		t, err := time.Parse("2006", s)
		return t, false, err == nil
	}
	return time.Time{}, false, false
}

// buildPayload turns stored scan records into one user's payload. visible limits it to the
// artists the user can see (nil means all); plays maps artist ID to the user's play count.
func buildPayload(records []artistRecord, noMbid []ArtistRef, visible map[string]bool, plays map[string]int,
	opt buildOptions, scanDone, now time.Time) Payload {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	windowStart := today.AddDate(0, 0, -opt.NewWindowDays)
	p := Payload{
		Version:            payloadVersion,
		GeneratedAt:        now.UTC().Format(time.RFC3339),
		NewWindowDays:      opt.NewWindowDays,
		NewReleases:        []NewRelease{},
		MissingByArtist:    []ArtistMissing{},
		ArtistsWithoutMbid: []ArtistRef{},
		ArtistsNotFound:    []ArtistRef{},
	}
	if !scanDone.IsZero() {
		p.ScanCompletedAt = scanDone.UTC().Format(time.RFC3339)
	}
	weight := func(id string) int {
		if !opt.WeightByPlays {
			return 0
		}
		return plays[id]
	}
	for _, r := range records {
		if visible != nil && !visible[r.ArtistID] {
			continue
		}
		if r.Error == errArtistNotFound {
			p.ArtistsNotFound = append(p.ArtistsNotFound, ArtistRef{r.ArtistID, r.Name})
			continue
		}
		if r.Error == "" { // otherwise the releases are unknown, but the lineup may not be
			p.Stats.ArtistsChecked++
		}
		am := ArtistMissing{ArtistID: r.ArtistID, ArtistName: r.Name, ArtistMbid: r.MBID,
			OwnedAlbumCount: r.Owned, Plays: weight(r.ArtistID), Missing: []Album{}}
		for _, g := range r.Groups {
			if !opt.Filter.include(g) {
				continue
			}
			d, precise, ok := parseDate(g.Date)
			future := ok && d.After(today)
			// A bare future year ("2027") is vague, but still an announcement.
			if ok && (precise || future) && !d.Before(windowStart) && (!future || opt.Upcoming) {
				p.NewReleases = append(p.NewReleases, NewRelease{ArtistID: r.ArtistID, ArtistName: r.Name,
					ArtistMbid: r.MBID, Album: toAlbum(g), Upcoming: future, Owned: g.Owned, Plays: weight(r.ArtistID)})
			}
			if !g.Owned && !future {
				am.Missing = append(am.Missing, toAlbum(g))
			}
		}
		if opt.Lineups && r.Band != nil {
			if changes := r.Band.recentChanges(today.AddDate(0, -opt.LineupMonths, 0)); len(changes) > 0 {
				p.Lineups = append(p.Lineups, ArtistLineup{ArtistID: r.ArtistID, ArtistName: r.Name, ArtistMbid: r.MBID,
					Changes: changes, Current: r.Band.current(), MusicBrainzURL: "https://musicbrainz.org/artist/" + r.MBID + "/relationships"})
				p.Stats.LineupChanges += len(changes)
			}
		}
		if len(am.Missing) > 0 {
			sort.SliceStable(am.Missing, func(i, j int) bool { return am.Missing[i].ReleaseDate < am.Missing[j].ReleaseDate })
			p.MissingByArtist = append(p.MissingByArtist, am)
			p.Stats.MissingAlbums += len(am.Missing)
		}
	}
	for _, a := range noMbid {
		if visible == nil || visible[a.ArtistID] {
			p.ArtistsWithoutMbid = append(p.ArtistsWithoutMbid, a)
		}
	}
	sort.SliceStable(p.NewReleases, func(i, j int) bool {
		a, b := p.NewReleases[i], p.NewReleases[j]
		if a.ReleaseDate != b.ReleaseDate {
			return a.ReleaseDate > b.ReleaseDate
		}
		if a.Plays != b.Plays {
			return a.Plays > b.Plays
		}
		return strings.ToLower(a.ArtistName) < strings.ToLower(b.ArtistName)
	})
	sort.SliceStable(p.MissingByArtist, func(i, j int) bool {
		a, b := p.MissingByArtist[i], p.MissingByArtist[j]
		if a.Plays != b.Plays {
			return a.Plays > b.Plays
		}
		return strings.ToLower(a.ArtistName) < strings.ToLower(b.ArtistName)
	})
	sort.SliceStable(p.Lineups, func(i, j int) bool { return p.Lineups[i].Changes[0].Date > p.Lineups[j].Changes[0].Date })
	byName := func(s []ArtistRef) {
		sort.SliceStable(s, func(i, j int) bool { return strings.ToLower(s[i].ArtistName) < strings.ToLower(s[j].ArtistName) })
	}
	byName(p.ArtistsWithoutMbid)
	byName(p.ArtistsNotFound)
	p.Stats.ArtistsWithMissing = len(p.MissingByArtist)
	p.Stats.NewReleases = len(p.NewReleases)
	return p
}
