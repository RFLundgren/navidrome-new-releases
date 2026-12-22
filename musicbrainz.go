package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

const (
	mbBase    = "https://musicbrainz.org/ws/2/"
	userAgent = "NavidromeNewReleases/" + pluginVersion + " ( https://github.com/RFLundgren/navidrome-new-releases )"
	// MusicBrainz allows one request a second per address, shared with Navidrome's own lookups. The
	// queue spaces task starts, so leave room for one to read the library before it asks.
	mbGapMs    = 1500
	mbPageSize = 100
	mbMaxPages = 5
	// Various Artists has thousands of release groups and is never "your artist".
	variousArtistsMBID = "89ad4ac3-39f7-470e-963a-56509c546377"
)

var (
	errNotFound = errors.New("not found")
	errLater    = errors.New("waiting for MusicBrainz") // this task has had its request; another task carries on
)

var nowFn = time.Now // swapped in tests

// Kept in place of an answer when there is none to keep.
const (
	answerNotFound = "404"
	answerGaveUp   = "busy"
)

// lookups is what one background task may ask MusicBrainz: a single request. Sleeping does nothing
// inside Navidrome's plugin sandbox, so the only real pause is the one the task queue leaves between
// tasks. An artist needing several requests takes several tasks, each handed the earlier answers.
type lookups struct {
	answers map[string]string // API path -> decoded and trimmed JSON, or one of the constants above
	lastTry bool              // the queue won't run this task again, so a busy answer is final
	sent    bool
	more    bool // another request is needed
	busy    bool // MusicBrainz turned the request away and it should be tried again later
}

// waiting reports whether the artist can't be finished in this task.
func (t *lookups) waiting() bool { return t.more || t.busy }

var current = &lookups{answers: map[string]string{}}

// mbGet decodes the JSON at a MusicBrainz API path into out, from the answers an earlier task
// passed on or with this task's one request. It returns errLater when the answer has to wait.
func mbGet(path string, out any) error {
	t := current
	if a, ok := t.answers[path]; ok {
		switch a {
		case answerNotFound:
			return errNotFound
		case answerGaveUp:
			return fmt.Errorf("MusicBrainz: gave up on %s, it was busy every time", path)
		}
		return json.Unmarshal([]byte(a), out)
	}
	if t.sent {
		t.more = true
		return errLater
	}
	t.sent = true
	resp, err := host.HTTPSend(host.HTTPRequest{
		Method: "GET", URL: mbBase + path, TimeoutMs: 20_000,
		Headers: map[string]string{"User-Agent": userAgent, "Accept": "application/json"},
	})
	switch {
	case err != nil || resp.StatusCode == 429 || resp.StatusCode >= 500:
		if !t.lastTry {
			t.busy = true
			return errLater
		}
		t.answers[path] = answerGaveUp
		return mbGet(path, out)
	case resp.StatusCode == 404 || resp.StatusCode == 400: // 400: a malformed ID in the tags
		t.answers[path] = answerNotFound
		return errNotFound
	case resp.StatusCode != 200:
		return fmt.Errorf("MusicBrainz: %s: HTTP %d", path, resp.StatusCode)
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return fmt.Errorf("MusicBrainz: parsing %s: %w", path, err)
	}
	trimmed, err := json.Marshal(out)
	if err != nil {
		return err
	}
	t.answers[path] = string(trimmed)
	return nil
}

type mbReleaseGroup struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	PrimaryType      string   `json:"primary-type"`
	SecondaryTypes   []string `json:"secondary-types"`
	FirstReleaseDate string   `json:"first-release-date"`
}

type mbSearch struct {
	Count         int              `json:"count"`
	Offset        int              `json:"offset"`
	ReleaseGroups []mbReleaseGroup `json:"release-groups"`
}

// validMBID reports whether s looks like a MusicBrainz ID, so it is safe to put in a search query.
func validMBID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
		} else if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// releaseGroupQuery is the search for an artist's release groups with at least one official
// release. Browsing instead would also return bootleg-only groups: hundreds of them for big artists.
func releaseGroupQuery(artistMBID, types string) string {
	var t []string
	for _, p := range strings.Split(types, "|") {
		t = append(t, "primarytype:"+p)
	}
	return `arid:"` + artistMBID + `" AND status:official AND (` + strings.Join(t, " OR ") + `)`
}

// fetchReleaseGroups lists the artist's release groups of the given primary types ("album|ep",
// optionally "|single") that have an official release, up to mbMaxPages pages. Live, compilation
// and other secondary types are kept and filtered later, so those settings need no rescan.
func fetchReleaseGroups(artistMBID, types string) ([]group, error) {
	if !validMBID(artistMBID) {
		return nil, errNotFound
	}
	var out []group
	for page := 0; page < mbMaxPages; page++ {
		var b mbSearch
		q := url.Values{}
		q.Set("query", releaseGroupQuery(artistMBID, types))
		q.Set("limit", strconv.Itoa(mbPageSize))
		q.Set("offset", strconv.Itoa(page*mbPageSize))
		q.Set("fmt", "json")
		if err := mbGet("release-group?"+q.Encode(), &b); err != nil {
			return nil, err
		}
		for _, rg := range b.ReleaseGroups {
			out = append(out, group{ID: rg.ID, Title: rg.Title, Type: rg.PrimaryType,
				Secondary: rg.SecondaryTypes, Date: rg.FirstReleaseDate})
		}
		if len(b.ReleaseGroups) < mbPageSize || (page+1)*mbPageSize >= b.Count {
			break
		}
		if page == mbMaxPages-1 {
			pdk.Log(pdk.LogInfo, fmt.Sprintf("New Releases: artist %s has %d release groups, only the first %d were read",
				artistMBID, b.Count, mbMaxPages*mbPageSize))
		}
	}
	if len(out) == 0 {
		// A search finds nothing for an unknown ID too; check the artist exists.
		var a struct {
			ID string `json:"id"`
		}
		if err := mbGet("artist/"+artistMBID+"?fmt=json", &a); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// releaseGroupOf returns the release group of a MusicBrainz release (an owned album's
// musicBrainzId). Answers are cached for good, since a release never changes group in practice.
func releaseGroupOf(releaseMBID string) (string, error) {
	key := "nr:rel:" + releaseMBID
	if raw, ok, err := host.KVStoreGet(key); err == nil && ok {
		return string(raw), nil
	}
	var r struct {
		ReleaseGroup struct {
			ID string `json:"id"`
		} `json:"release-group"`
	}
	err := mbGet("release/"+url.PathEscape(releaseMBID)+"?inc=release-groups&fmt=json", &r)
	if err != nil && !errors.Is(err, errNotFound) {
		return "", err
	}
	// A release MusicBrainz doesn't know is cached as "" so it isn't asked about again.
	_ = host.KVStoreSet(key, []byte(r.ReleaseGroup.ID))
	return r.ReleaseGroup.ID, nil
}
