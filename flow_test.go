package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/action"
	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/scheduler"
	"github.com/navidrome/navidrome/plugins/pdk/go/taskworker"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	rhMBID   = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	goneMBID = "11111111-2222-4333-8444-555555555555"
)

// dyn makes a mocked call compute its return values from its arguments.
func dyn(c *mock.Call, f func(args mock.Arguments) mock.Arguments) {
	c.Run(func(args mock.Arguments) { c.ReturnArguments = f(args) }).Maybe()
}

type fakeServer struct {
	t         *testing.T
	kv        map[string][]byte
	queued    [][]byte
	comments  map[string]string // user -> last playlist comment
	mbCalls   []string
	busyOnce  bool
	config    map[string]string
	userAgent string
	band      string // what MusicBrainz answers for Radiohead's lineup
	bandDown  bool
}

func newFakeServer(t *testing.T) *fakeServer {
	f := &fakeServer{t: t, kv: map[string][]byte{}, comments: map[string]string{}, busyOnce: true, config: map[string]string{}, band: radioheadBand}
	for _, m := range []*mock.Mock{&host.KVStoreMock.Mock, &host.SubsonicAPIMock.Mock, &host.HTTPMock.Mock,
		&host.TaskMock.Mock, &host.UsersMock.Mock, &host.ConfigMock.Mock, &host.SchedulerMock.Mock, &pdk.PDKMock.Mock} {
		m.ExpectedCalls, m.Calls = nil, nil
	}
	clock := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	nowFn = func() time.Time { clock = clock.Add(10 * time.Millisecond); return clock }
	t.Cleanup(func() { nowFn = time.Now })

	pdk.PDKMock.On("Log", mock.Anything, mock.Anything).Return().Maybe()
	dyn(host.ConfigMock.On("Get", mock.Anything), func(a mock.Arguments) mock.Arguments {
		v, ok := f.config[a.String(0)]
		return mock.Arguments{v, ok}
	})
	host.ConfigMock.On("GetInt", mock.Anything).Return(int64(0), false).Maybe()

	dyn(host.KVStoreMock.On("Get", mock.Anything), func(a mock.Arguments) mock.Arguments {
		v, ok := f.kv[a.String(0)]
		return mock.Arguments{v, ok, nil}
	})
	dyn(host.KVStoreMock.On("Set", mock.Anything, mock.Anything), func(a mock.Arguments) mock.Arguments {
		f.kv[a.String(0)] = a.Get(1).([]byte)
		return mock.Arguments{nil}
	})
	dyn(host.KVStoreMock.On("Delete", mock.Anything), func(a mock.Arguments) mock.Arguments {
		delete(f.kv, a.String(0))
		return mock.Arguments{nil}
	})
	dyn(host.KVStoreMock.On("List", mock.Anything), func(a mock.Arguments) mock.Arguments {
		var keys []string
		for k := range f.kv {
			if strings.HasPrefix(k, a.String(0)) {
				keys = append(keys, k)
			}
		}
		return mock.Arguments{keys, nil}
	})
	dyn(host.KVStoreMock.On("GetMany", mock.Anything), func(a mock.Arguments) mock.Arguments {
		out := map[string][]byte{}
		for _, k := range a.Get(0).([]string) {
			if v, ok := f.kv[k]; ok {
				out[k] = v
			}
		}
		return mock.Arguments{out, nil}
	})

	host.UsersMock.On("GetAdmins").Return([]host.User{{UserName: "admin", IsAdmin: true}}, nil).Maybe()
	host.UsersMock.On("GetUsers").Return([]host.User{{UserName: "admin"}, {UserName: "bob"}}, nil).Maybe()
	host.TaskMock.On("ClearQueue", queueName).Return(int64(0), nil).Maybe()
	host.TaskMock.On("CreateQueue", mock.Anything, mock.Anything).Return(nil).Maybe()
	dyn(host.TaskMock.On("Enqueue", queueName, mock.Anything), func(a mock.Arguments) mock.Arguments {
		f.queued = append(f.queued, a.Get(1).([]byte))
		return mock.Arguments{fmt.Sprintf("t%d", len(f.queued)), nil}
	})

	dyn(host.SubsonicAPIMock.On("Call", mock.Anything), func(a mock.Arguments) mock.Arguments {
		return mock.Arguments{f.subsonic(a.String(0)), nil}
	})
	dyn(host.HTTPMock.On("Send", mock.Anything), func(a mock.Arguments) mock.Arguments {
		req := a.Get(0).(host.HTTPRequest)
		f.userAgent = req.Headers["User-Agent"]
		return mock.Arguments{f.mb(req.URL), nil}
	})
	return f
}

func ok(body string) string {
	if body == "" {
		return `{"subsonic-response":{"status":"ok"}}`
	}
	return `{"subsonic-response":{"status":"ok",` + body + `}}`
}

func (f *fakeServer) subsonic(uri string) string {
	parts := strings.SplitN(uri, "?", 2)
	q, _ := url.ParseQuery(parts[1])
	user := q.Get("u")
	switch parts[0] {
	case "getArtists":
		if user == "bob" {
			return ok(`"artists":{"index":[{"name":"R","artist":[{"id":"a1","name":"Radiohead","albumCount":2,"musicBrainzId":"` + rhMBID + `"}]}]}`)
		}
		return ok(`"artists":{"index":[
			{"name":"A","artist":[{"id":"a2","name":"Air","albumCount":3}]},
			{"name":"G","artist":[{"id":"a3","name":"Gone","albumCount":1,"musicBrainzId":"` + goneMBID + `"}]},
			{"name":"R","artist":[{"id":"a1","name":"Radiohead","albumCount":2,"musicBrainzId":"` + rhMBID + `"}]},
			{"name":"V","artist":[{"id":"a4","name":"Various Artists","albumCount":9,"musicBrainzId":"` + variousArtistsMBID + `"}]}]}`)
	case "getArtist":
		if q.Get("id") == "a1" {
			return ok(`"artist":{"id":"a1","album":[{"name":"OK Computer (Collector's Edition)"},{"name":"OKNOTOK 1997 2017","musicBrainzId":"rel-ok"}]}`)
		}
		return ok(`"artist":{"id":"` + q.Get("id") + `"}`)
	case "getAlbumList2":
		return ok(`"albumList2":{"album":[{"artistId":"a1","playCount":7},{"artistId":"a1","playCount":3}]}`)
	case "getPlaylists":
		return ok(`"playlists":{}`)
	case "createPlaylist":
		return ok(`"playlist":{"id":"pl-` + user + `"}`)
	case "updatePlaylist":
		f.comments[user] = q.Get("comment")
		return ok("")
	}
	return `{"subsonic-response":{"status":"failed","error":{"code":0,"message":"unexpected ` + parts[0] + `"}}}`
}

const radioheadGroups = `{"count":5,"offset":0,"release-groups":[
	{"id":"rg1","title":"Pablo Honey","primary-type":"Album","secondary-types":[],"first-release-date":"1993-02-22"},
	{"id":"rg2","title":"OK Computer","primary-type":"Album","secondary-types":[],"first-release-date":"1997-05-21"},
	{"id":"rg3","title":"OK Computer OKNOTOK 1997 2017","primary-type":"Album","secondary-types":["Compilation"],"first-release-date":"2017-06-23"},
	{"id":"rg4","title":"Creep","primary-type":"Single","secondary-types":[],"first-release-date":"1992-09-21"},
	{"id":"rg5","title":"Brand New","primary-type":"Album","secondary-types":[],"first-release-date":"2026-12-05"}]}`

const radioheadBand = `{"type":"Group","life-span":{"begin":"1985"},"relations":[
	{"type":"member of band","direction":"backward","begin":"1985","attributes":["lead vocals","original"],"artist":{"id":"p1","name":"Thom Yorke"}},
	{"type":"member of band","direction":"backward","begin":"2026-11-02","attributes":["drums (drum set)"],"artist":{"id":"p2","name":"New Drummer"}}]}`

func (f *fakeServer) mb(rawURL string) *host.HTTPResponse {
	f.mbCalls = append(f.mbCalls, rawURL)
	u, _ := url.Parse(rawURL)
	switch {
	case strings.HasSuffix(u.Path, "/release-group") && strings.Contains(u.Query().Get("query"), `arid:"`+rhMBID+`"`):
		if f.busyOnce {
			f.busyOnce = false
			return &host.HTTPResponse{StatusCode: 503, Body: []byte(`{"error":"busy"}`)}
		}
		query := u.Query().Get("query")
		require.Contains(f.t, query, "status:official")
		var b mbSearch
		_ = json.Unmarshal([]byte(radioheadGroups), &b)
		kept := b.ReleaseGroups[:0]
		for _, g := range b.ReleaseGroups {
			if strings.Contains(query, "primarytype:"+strings.ToLower(g.PrimaryType)) {
				kept = append(kept, g)
			}
		}
		b.ReleaseGroups, b.Count = kept, len(kept)
		body, _ := json.Marshal(b)
		return &host.HTTPResponse{StatusCode: 200, Body: body}
	case strings.HasSuffix(u.Path, "/release-group"):
		return &host.HTTPResponse{StatusCode: 200, Body: []byte(`{"count":0,"offset":0,"release-groups":[]}`)}
	case strings.HasSuffix(u.Path, "/artist/"+rhMBID) && u.Query().Get("inc") == "artist-rels":
		if f.bandDown {
			return &host.HTTPResponse{StatusCode: 500}
		}
		return &host.HTTPResponse{StatusCode: 200, Body: []byte(f.band)}
	case strings.HasSuffix(u.Path, "/release/rel-ok"):
		return &host.HTTPResponse{StatusCode: 200, Body: []byte(`{"id":"rel-ok","release-group":{"id":"rg3"}}`)}
	}
	return &host.HTTPResponse{StatusCode: 404, Body: []byte(`{"error":"Not Found"}`)}
}

// runQueue runs tasks as Navidrome's queue does: a failed one goes to the back and is tried again,
// up to busyRetries times.
func (f *fakeServer) runQueue(t *testing.T) {
	p := &plugin{}
	attempts := map[string]int32{}
	for len(f.queued) > 0 {
		job := f.queued[0]
		f.queued = f.queued[1:]
		attempts[string(job)]++
		before := len(host.HTTPMock.Calls)
		_, err := p.OnTaskExecute(taskworker.TaskExecuteRequest{QueueName: queueName, Payload: job, Attempt: attempts[string(job)]})
		require.LessOrEqual(t, len(host.HTTPMock.Calls)-before, 1, "a task may send one request")
		if err != nil {
			require.LessOrEqual(t, attempts[string(job)], int32(busyRetries), "failed on its last try: %v", err)
			f.queued = append(f.queued, job)
		}
	}
}

func (f *fakeServer) payload(t *testing.T, user string) Payload {
	var p Payload
	require.NoError(t, json.Unmarshal([]byte(f.comments[user]), &p), f.comments[user])
	return p
}

func TestFullScan(t *testing.T) {
	f := newFakeServer(t)

	n, err := startScan(false)
	require.NoError(t, err)
	require.Equal(t, 2, n) // Radiohead and Gone; Air has no ID, Various Artists is skipped
	require.Len(t, f.queued, 2)

	f.runQueue(t)

	require.Contains(t, f.userAgent, "NavidromeNewReleases/")
	admin := f.payload(t, "admin")
	require.Equal(t, []ArtistRef{{"a2", "Air"}}, admin.ArtistsWithoutMbid)
	require.Equal(t, []ArtistRef{{"a3", "Gone"}}, admin.ArtistsNotFound)
	require.Len(t, admin.MissingByArtist, 1)
	rh := admin.MissingByArtist[0]
	require.Equal(t, "Radiohead", rh.ArtistName)
	require.Equal(t, 10, rh.Plays)
	require.Len(t, rh.Missing, 2) // OK Computer owned by title, OKNOTOK by release lookup, single filtered
	require.Equal(t, "Pablo Honey", rh.Missing[0].Title)
	require.Len(t, admin.NewReleases, 1)
	require.Equal(t, "Brand New", admin.NewReleases[0].Title)

	// The OKNOTOK release was looked up once and cached; it maps to rg3 (owned, a compilation).
	var rec artistRecord
	require.NoError(t, json.Unmarshal(f.kv[keyArtistPref+"a1"], &rec))
	for _, g := range rec.Groups {
		if g.ID == "rg3" || g.ID == "rg2" {
			require.True(t, g.Owned, g.Title)
		}
	}
	require.Equal(t, "rg3", string(f.kv["nr:rel:rel-ok"]))

	bob := f.payload(t, "bob")
	require.Empty(t, bob.ArtistsWithoutMbid) // bob can't see Air or Gone
	require.Empty(t, bob.ArtistsNotFound)
	require.Len(t, bob.MissingByArtist, 1)

	st, err := loadState()
	require.NoError(t, err)
	require.NotZero(t, st.CompletedAt)

	// A second scan reuses the cached release lookup.
	calls := len(f.mbCalls)
	_, err = startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	require.Equal(t, 4, len(f.mbCalls)-calls) // one search per artist, one lineup, the unknown artist check, no release lookup
}

// A scan by 0.2.0 or earlier may have lost lookups, so it is replaced even while it is running.
func TestOlderScanIsReplaced(t *testing.T) {
	f := newFakeServer(t)
	_, err := startScan(false)
	require.NoError(t, err)
	st, _ := loadState()
	old := st.ID
	_, err = startScan(false)
	require.NoError(t, err)
	st, _ = loadState()
	require.Equal(t, old, st.ID, "a current scan is left to finish")

	st.Revision = 0
	saveState(st)
	host.SchedulerMock.On("ScheduleRecurring", mock.Anything, mock.Anything, mock.Anything).Return("", nil)
	host.SchedulerMock.On("ScheduleOneTime", int32(20), "scan", oneTimeID).Return("", nil).Once()
	require.NoError(t, (&plugin{}).OnInit())
	host.SchedulerMock.AssertExpectations(t)
	_, err = startScan(false)
	require.NoError(t, err)
	st, _ = loadState()
	require.NotEqual(t, old, st.ID)
	f.runQueue(t)
	require.Len(t, f.payload(t, "admin").Lineups, 1)
}

// The lineup is still read when the release search is busy to the end.
func TestLineupSurvivesBusyReleases(t *testing.T) {
	f := newFakeServer(t)
	dyn(host.HTTPMock.On("Send", mock.Anything), func(a mock.Arguments) mock.Arguments {
		u := a.Get(0).(host.HTTPRequest).URL
		if strings.Contains(u, "/release-group") {
			return mock.Arguments{&host.HTTPResponse{StatusCode: 503}, nil}
		}
		return mock.Arguments{f.mb(u), nil}
	})
	host.HTTPMock.ExpectedCalls = host.HTTPMock.ExpectedCalls[len(host.HTTPMock.ExpectedCalls)-1:]
	_, err := startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	require.Len(t, f.payload(t, "admin").Lineups, 1)
	st, _ := loadState()
	require.NotZero(t, st.CompletedAt)
}

func TestStaleTaskIsSkipped(t *testing.T) {
	f := newFakeServer(t)
	_, err := startScan(false)
	require.NoError(t, err)
	old := f.queued[0]
	f.queued = nil
	_, err = startScan(true) // a forced rescan replaces the first
	require.NoError(t, err)
	msg, err := (&plugin{}).OnTaskExecute(taskworker.TaskExecuteRequest{Payload: old})
	require.NoError(t, err)
	require.Contains(t, msg, "older scan")
}

func TestFailedLookupKeepsPreviousResult(t *testing.T) {
	f := newFakeServer(t)
	_, err := startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	before := f.kv[keyArtistPref+"a1"]

	// MusicBrainz stays busy for the whole second scan.
	dyn(host.HTTPMock.On("Send", mock.Anything), func(mock.Arguments) mock.Arguments {
		return mock.Arguments{&host.HTTPResponse{StatusCode: 503}, nil}
	})
	host.HTTPMock.ExpectedCalls = host.HTTPMock.ExpectedCalls[len(host.HTTPMock.ExpectedCalls)-1:]
	_, err = startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	require.Equal(t, string(before), string(f.kv[keyArtistPref+"a1"]))
	require.Len(t, f.payload(t, "admin").MissingByArtist, 1)
}

func TestSettingsApplyWithoutRescan(t *testing.T) {
	f := newFakeServer(t)
	_, err := startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	calls := len(f.mbCalls)

	missingTitles := func() []string {
		var titles []string
		for _, a := range f.payload(t, "admin").MissingByArtist[0].Missing {
			titles = append(titles, a.Title)
		}
		return titles
	}
	f.config["includeCompilations"] = "true"
	msg, err := (&plugin{}).OnAction(action.ActionRequest{Name: actionPublish})
	require.NoError(t, err)
	require.Contains(t, msg, "rebuilt")
	require.Equal(t, calls, len(f.mbCalls))
	require.Equal(t, []string{"Pablo Honey", "Brand New"}, missingTitles()) // rg3 is owned through the release lookup

	// Singles were not fetched, so switching them on makes the reload schedule a scan, not a republish.
	f.config["includeSingles"] = "true"
	host.SchedulerMock.On("ScheduleRecurring", mock.Anything, mock.Anything, mock.Anything).Return("", nil)
	host.SchedulerMock.On("ScheduleOneTime", int32(20), "scan", oneTimeID).Return("", nil).Once()
	require.NoError(t, (&plugin{}).OnInit())
	host.SchedulerMock.AssertExpectations(t)
	require.NoError(t, (&plugin{}).OnCallback(scheduler.SchedulerCallbackRequest{Payload: "scan"}))
	f.runQueue(t)
	require.Equal(t, []string{"Creep", "Pablo Honey", "Brand New"}, missingTitles())

	// With singles fetched, a later reload just republishes.
	host.SchedulerMock.ExpectedCalls = nil
	host.SchedulerMock.On("ScheduleRecurring", mock.Anything, mock.Anything, mock.Anything).Return("", nil)
	host.SchedulerMock.On("ScheduleOneTime", int32(20), "publish", oneTimeID).Return("", nil).Once()
	require.NoError(t, (&plugin{}).OnInit())
	host.SchedulerMock.AssertExpectations(t)
}

func TestUsersSetting(t *testing.T) {
	f := newFakeServer(t)
	f.config["users"] = " bob , "
	_, err := startScan(false)
	require.NoError(t, err)
	f.runQueue(t)
	require.Contains(t, f.comments, "bob")
	require.NotContains(t, f.comments, "admin")
}
