package main

import (
	"strings"
	"unicode"
)

// group is one MusicBrainz release group by an artist, as stored after a scan.
// Short JSON names keep the per-artist records small in the key-value store.
type group struct {
	ID        string   `json:"i"`
	Title     string   `json:"t"`
	Type      string   `json:"p,omitempty"` // primary type: Album, EP, Single, Broadcast, Other
	Secondary []string `json:"s,omitempty"` // Live, Compilation, Soundtrack, Remix, ...
	Date      string   `json:"d,omitempty"` // first release date: YYYY, YYYY-MM or YYYY-MM-DD
	Owned     bool     `json:"o,omitempty"`
}

// ownedAlbum is an album in the library credited to the artist.
type ownedAlbum struct {
	Name        string
	ReleaseMBID string
}

// editionWords mark a " - ..." title suffix as an edition note rather than part of the title.
var editionWords = []string{"remaster", "deluxe", "edition", "version", "expanded", "anniversary", "bonus", "mono", "stereo", "reissue", "special"}

// normalizeTitle folds an album title so that "OK Computer (Collector's Edition)",
// "OK Computer [Remastered]" and "ok computer" compare equal.
func normalizeTitle(s string) string {
	t := strings.ToLower(strings.TrimSpace(s))
	if i := strings.LastIndex(t, " - "); i > 0 {
		suffix := t[i:]
		for _, w := range editionWords {
			if strings.Contains(suffix, w) {
				t = t[:i]
				break
			}
		}
	}
	// Drop bracketed notes: (Deluxe), [2011 Remaster], {Live}.
	var b strings.Builder
	depth := 0
	for _, r := range t {
		switch r {
		case '(', '[', '{':
			depth++
			continue
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 {
			b.WriteRune(r)
		}
	}
	t = strings.ReplaceAll(b.String(), "&", " and ")
	var out strings.Builder
	space := false
	for _, r := range t {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && out.Len() > 0 {
				out.WriteByte(' ')
			}
			out.WriteRune(r)
			space = false
		} else if r != '\'' && r != '’' {
			space = true
		}
	}
	if out.Len() == 0 {
		// A title made only of brackets or symbols: compare it as written.
		return strings.ToLower(strings.TrimSpace(s))
	}
	return out.String()
}

// markOwnedByTitle flags every group whose title matches an owned album and returns the owned
// albums that matched nothing, so their release IDs can be looked up instead.
func markOwnedByTitle(groups []group, owned []ownedAlbum) []ownedAlbum {
	byTitle := map[string][]int{}
	for i, g := range groups {
		k := normalizeTitle(g.Title)
		byTitle[k] = append(byTitle[k], i)
	}
	var unmatched []ownedAlbum
	for _, a := range owned {
		idx, ok := byTitle[normalizeTitle(a.Name)]
		if !ok {
			unmatched = append(unmatched, a)
			continue
		}
		for _, i := range idx {
			groups[i].Owned = true
		}
	}
	return unmatched
}

// markOwnedByID flags the group with the given release-group ID. It reports whether one matched.
func markOwnedByID(groups []group, rgID string) bool {
	for i := range groups {
		if groups[i].ID == rgID {
			groups[i].Owned = true
			return true
		}
	}
	return false
}

// typeFilter says which kinds of release group to show.
type typeFilter struct {
	EPs, Singles, Live, Compilations, Other bool
}

func (f typeFilter) include(g group) bool {
	switch g.Type {
	case "Album":
	case "EP":
		if !f.EPs {
			return false
		}
	case "Single":
		if !f.Singles {
			return false
		}
	default: // Broadcast, Other or untyped
		return false
	}
	for _, s := range g.Secondary {
		switch s {
		case "Live":
			if !f.Live {
				return false
			}
		case "Compilation":
			if !f.Compilations {
				return false
			}
		default: // Soundtrack, Remix, DJ-mix, Mixtape/Street, Demo, Interview, Spokenword, Audiobook, ...
			if !f.Other {
				return false
			}
		}
	}
	return true
}
