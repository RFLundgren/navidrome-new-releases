package main

import (
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	changeJoined    = "joined"
	changeLeft      = "left"
	changeDisbanded = "disbanded"

	typePerson = "Person"
)

// member is one stretch of time somebody spent in a band, as stored after a scan. Someone who left
// and came back has two.
type member struct {
	Name  string   `json:"n"`
	MBID  string   `json:"m"`
	Roles []string `json:"r,omitempty"`
	Begin string   `json:"b,omitempty"` // YYYY, YYYY-MM or YYYY-MM-DD
	End   string   `json:"e,omitempty"`
	Ended bool     `json:"x,omitempty"` // no longer a member, even when MusicBrainz has no end date
}

// bandInfo is what MusicBrainz knows about the artist itself: its type, life span and members.
type bandInfo struct {
	Type    string   `json:"t,omitempty"` // Group, Person, Orchestra, ...
	Begin   string   `json:"b,omitempty"`
	End     string   `json:"e,omitempty"`
	Members []member `json:"m,omitempty"`
}

type mbArtist struct {
	Type     string `json:"type"`
	LifeSpan struct {
		Begin string `json:"begin"`
		End   string `json:"end"`
	} `json:"life-span"`
	Relations []struct {
		Type       string   `json:"type"`
		Direction  string   `json:"direction"`
		Begin      string   `json:"begin"`
		End        string   `json:"end"`
		Ended      bool     `json:"ended"`
		Attributes []string `json:"attributes"`
		Artist     struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"artist"`
	} `json:"relations"`
}

// fetchBand reads an artist's type, life span and members from MusicBrainz.
func fetchBand(artistMBID string) (*bandInfo, error) {
	if !validMBID(artistMBID) {
		return nil, errNotFound
	}
	var a mbArtist
	if err := mbGet("artist/"+url.PathEscape(artistMBID)+"?inc=artist-rels&fmt=json", &a); err != nil {
		return nil, err
	}
	b := &bandInfo{Type: a.Type, Begin: a.LifeSpan.Begin, End: a.LifeSpan.End}
	for _, r := range a.Relations {
		// "backward" lists the people in this band; "forward" would be the bands this person is in.
		if r.Type != "member of band" || r.Direction != "backward" || r.Artist.Name == "" {
			continue
		}
		var roles []string
		for _, attr := range r.Attributes {
			if attr != "original" && attr != "additional" && attr != "minor" {
				roles = append(roles, strings.TrimSuffix(attr, " (drum set)"))
			}
		}
		b.Members = append(b.Members, member{Name: r.Artist.Name, MBID: r.Artist.ID, Roles: roles,
			Begin: r.Begin, End: r.End, Ended: r.Ended || r.End != ""})
	}
	b.Members = mergeStints(b.Members)
	return b, nil
}

// mergeStints joins entries for the same person that overlap or follow on directly. MusicBrainz
// often has one entry per instrument, and a switch of instrument is not a departure.
func mergeStints(in []member) []member {
	byPerson := map[string][]member{}
	var order []string
	for _, m := range in {
		if _, ok := byPerson[m.MBID]; !ok {
			order = append(order, m.MBID)
		}
		byPerson[m.MBID] = append(byPerson[m.MBID], m)
	}
	var out []member
	for _, id := range order {
		stints := byPerson[id]
		sort.SliceStable(stints, func(i, j int) bool { return stints[i].Begin < stints[j].Begin })
		cur := stints[0]
		for _, s := range stints[1:] {
			if !continues(cur, s) {
				out = append(out, cur)
				cur = s
				continue
			}
			cur.Roles = union(cur.Roles, s.Roles)
			switch {
			case !cur.Ended || !s.Ended:
				cur.End, cur.Ended = "", false
			case s.End > cur.End:
				cur.End = s.End
			}
		}
		out = append(out, cur)
	}
	return out
}

// continues reports whether next starts before cur ended, or within about a month of it.
// Missing dates count as touching: with nothing to tell two entries apart, they are one stay.
func continues(cur, next member) bool {
	if !cur.Ended || cur.End == "" || next.Begin == "" {
		return true
	}
	if strings.HasPrefix(cur.End, next.Begin) || strings.HasPrefix(next.Begin, cur.End) {
		return true
	}
	end, _, ok1 := parseDate(cur.End)
	begin, _, ok2 := parseDate(next.Begin)
	return ok1 && ok2 && begin.Before(end.AddDate(0, 0, 32))
}

func union(a, b []string) []string {
	out := append([]string{}, a...)
	for _, s := range b {
		found := false
		for _, have := range out {
			found = found || have == s
		}
		if !found {
			out = append(out, s)
		}
	}
	return out
}

// LineupMember is somebody in the band now.
type LineupMember struct {
	Name  string   `json:"name"`
	Roles []string `json:"roles,omitempty"`
	Since string   `json:"since,omitempty"`
}

// LineupChange is somebody joining or leaving, or the band ending.
type LineupChange struct {
	Kind  string   `json:"kind"` // joined, left or disbanded
	Date  string   `json:"date"`
	Name  string   `json:"name,omitempty"`
	Roles []string `json:"roles,omitempty"`
}

type ArtistLineup struct {
	ArtistID       string         `json:"artistId"`
	ArtistName     string         `json:"artistName"`
	ArtistMbid     string         `json:"artistMbid"`
	Changes        []LineupChange `json:"changes"`
	Current        []LineupMember `json:"current"`
	MusicBrainzURL string         `json:"musicBrainzUrl"`
}

// recentChanges lists dated changes since the given day, newest first.
func (b *bandInfo) recentChanges(since time.Time) []LineupChange {
	var out []LineupChange
	recent := func(date string) bool {
		d, precise, ok := parseDate(date)
		if !ok {
			return false
		}
		if !precise {
			d = d.AddDate(1, 0, -1) // a bare year may mean any day in it
		}
		return !d.Before(since)
	}
	for _, m := range b.Members {
		// Founding members of a young band did not "join" it.
		founding := b.Begin != "" && (strings.HasPrefix(m.Begin, b.Begin) || strings.HasPrefix(b.Begin, m.Begin))
		if recent(m.Begin) && !founding {
			out = append(out, LineupChange{Kind: changeJoined, Date: m.Begin, Name: m.Name, Roles: m.Roles})
		}
		// Everybody's stay ends when the band does; that is one piece of news, not five.
		withBand := b.End != "" && (strings.HasPrefix(m.End, b.End) || strings.HasPrefix(b.End, m.End))
		if recent(m.End) && !withBand {
			out = append(out, LineupChange{Kind: changeLeft, Date: m.End, Name: m.Name, Roles: m.Roles})
		}
	}
	if recent(b.End) {
		out = append(out, LineupChange{Kind: changeDisbanded, Date: b.End})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	return out
}

func (b *bandInfo) current() []LineupMember {
	out := []LineupMember{}
	if b.End != "" {
		return out
	}
	for _, m := range b.Members {
		if !m.Ended {
			out = append(out, LineupMember{Name: m.Name, Roles: m.Roles, Since: m.Begin})
		}
	}
	return out
}
