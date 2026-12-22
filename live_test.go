package main

import (
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// TestLiveMusicBrainz runs the real lookups against musicbrainz.org. Set NR_LIVE=1 to run it.
func TestLiveMusicBrainz(t *testing.T) {
	if os.Getenv("NR_LIVE") == "" {
		t.Skip("set NR_LIVE=1 to call musicbrainz.org")
	}
	f := newFakeServer(t)
	nowFn = time.Now
	var stamps []time.Time
	dyn(host.HTTPMock.On("Send", mock.Anything), func(a mock.Arguments) mock.Arguments {
		r := a.Get(0).(host.HTTPRequest)
		stamps = append(stamps, time.Now())
		req, _ := http.NewRequest(r.Method, r.URL, nil)
		for k, v := range r.Headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return mock.Arguments{nil, err}
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		t.Logf("%d %s", resp.StatusCode, r.URL)
		return mock.Arguments{&host.HTTPResponse{StatusCode: int32(resp.StatusCode), Body: body}, nil}
	})
	host.HTTPMock.ExpectedCalls = host.HTTPMock.ExpectedCalls[len(host.HTTPMock.ExpectedCalls)-1:]

	// Radiohead: over 400 album and EP groups, but only about 40 with an official release.
	var groups []group
	err := asTasks(func() (err error) {
		groups, err = fetchReleaseGroups("a74b1b7f-71a5-4011-9441-d0b5e4122711", "album|ep")
		return err
	})
	require.NoError(t, err)
	t.Logf("Radiohead: %d release groups", len(groups))
	require.Greater(t, len(groups), 30)
	require.Less(t, len(groups), 100)
	unmatched := markOwnedByTitle(groups, []ownedAlbum{{Name: "OK Computer (Collector's Edition)"}, {Name: "In Rainbows"}})
	require.Empty(t, unmatched)
	studio := 0
	for _, g := range groups {
		if (typeFilter{}).include(g) {
			studio++
			t.Logf("  %s %-6s owned=%-5v %s", g.Date, g.Type, g.Owned, g.Title)
		}
	}
	require.GreaterOrEqual(t, studio, 9)

	// A pressing of OK Computer maps to the OK Computer release group.
	var rg string
	err = asTasks(func() (err error) {
		rg, err = releaseGroupOf("1834eae1-741b-3c03-9ca5-0df3decb43ea")
		return err
	})
	require.NoError(t, err)
	require.Equal(t, "b1392450-e666-3926-a536-22c65f834433", rg)

	// Unknown artist ID.
	err = asTasks(func() error {
		_, err := fetchReleaseGroups("00000000-0000-0000-0000-000000000000", "album|ep")
		return err
	})
	require.ErrorIs(t, err, errNotFound)

	for i := 1; i < len(stamps); i++ {
		require.GreaterOrEqual(t, stamps[i].Sub(stamps[i-1]), time.Second)
	}
	_ = f
}

// asTasks repeats fn with a pause between requests, as the task queue does.
func asTasks(fn func() error) error {
	answers := map[string]string{}
	for {
		current = &lookups{answers: answers}
		if err := fn(); !current.waiting() {
			return err
		}
		time.Sleep(mbGapMs * time.Millisecond)
	}
}
