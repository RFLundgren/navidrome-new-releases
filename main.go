package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/action"
	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/lifecycle"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
	"github.com/navidrome/navidrome/plugins/pdk/go/scheduler"
	"github.com/navidrome/navidrome/plugins/pdk/go/taskworker"
)

const (
	pluginVersion = "0.2.1"
	logPrefix     = "New Releases: "

	queueName         = "artists"
	weeklyID          = "nr:weekly-scan"
	dailyID           = "nr:daily-publish"
	oneTimeID         = "nr:one-time"
	actionScanNow     = "scanNow"
	actionPublish     = "publishNow"
	defaultCron       = "0 3 * * 0" // Sunday 03:00, server time
	dailyCron         = "30 4 * * *"
	maxLookups        = 15 // release lookups for owned albums whose title matched nothing, per artist per scan
	staleScanAfter    = 6 * time.Hour
	busyRetries       = 7      // over about 40 minutes. Raise scanRevision when changing it: queued tasks keep the old limit
	busyBackoffMs     = 20_000 // doubles each time
	scanRevision      = 2      // raise it when an update has to scan again
	errArtistNotFound = "artist not found on MusicBrainz"

	keyScan        = "nr:scan"
	keyScanArtists = "nr:scan:artists"
	keyScanNoMbid  = "nr:scan:nombid"
	keyArtistPref  = "nr:artist:"
)

type scanState struct {
	ID          int64 `json:"id"`
	StartedAt   int64 `json:"startedAt"`
	CompletedAt int64 `json:"completedAt,omitempty"`
	Total       int   `json:"total"`
	Remaining   int   `json:"remaining"`
	Singles     bool  `json:"singles,omitempty"` // singles were fetched (only when Include Singles is on)
	Lineups     bool  `json:"lineups,omitempty"` // band members were fetched (scans before 0.2.0 didn't)
	Revision    int   `json:"rev,omitempty"`     // scans before 0.2.1 lost lookups when MusicBrainz was busy
}

func (s scanState) running(now time.Time) bool {
	return s.ID != 0 && s.CompletedAt == 0 && now.Sub(time.UnixMilli(s.StartedAt)) < staleScanAfter
}

type scanArtist struct {
	ID   string `json:"i"`
	Name string `json:"n"`
	MBID string `json:"m"`
}

type artistJob struct {
	Scan   int64      `json:"scan"`
	Artist scanArtist `json:"artist"`
	// MusicBrainz answers that earlier tasks for this artist already have.
	Answers map[string]string `json:"answers,omitempty"`
}

func init() {
	p := &plugin{}
	lifecycle.Register(p)
	scheduler.Register(p)
	taskworker.Register(p)
	action.Register(p)
}

type plugin struct{}

func (p *plugin) OnInit() error {
	if err := host.TaskCreateQueue(queueName, host.QueueConfig{
		Concurrency: 1, MaxRetries: busyRetries, BackoffMs: busyBackoffMs, DelayMs: mbGapMs,
	}); err != nil {
		pdk.Log(pdk.LogDebug, logPrefix+"queue not (re)created: "+err.Error())
	}
	cron := configString("cron", defaultCron)
	if _, err := host.SchedulerScheduleRecurring(cron, "scan", weeklyID); err != nil {
		return fmt.Errorf("scheduling the weekly scan: %w", err)
	}
	if _, err := host.SchedulerScheduleRecurring(dailyCron, "publish", dailyID); err != nil {
		pdk.Log(pdk.LogWarn, logPrefix+"could not schedule the daily refresh: "+err.Error())
	}
	pdk.Log(pdk.LogInfo, fmt.Sprintf(logPrefix+"version %s, weekly scan on cron %q", pluginVersion, cron))

	// First install: scan soon. Otherwise republish, so changed settings show without a rescan.
	st, _ := loadState()
	next := "publish"
	if st.ID == 0 || st.Revision < scanRevision || (st.CompletedAt == 0 && !st.running(nowFn())) {
		next = "scan"
	} else if st.CompletedAt != 0 && configBool("includeSingles", false) && !st.Singles {
		next = "scan" // singles were just switched on and the last scan didn't fetch them
	} else if st.CompletedAt != 0 && configBool("includeLineups", true) && !st.Lineups {
		next = "scan" // lineups were just switched on, or this is the first run after updating to 0.2.0
	} else if st.CompletedAt == 0 {
		return nil // a scan is under way and will publish when it ends
	}
	if _, err := host.SchedulerScheduleOneTime(20, next, oneTimeID); err != nil {
		pdk.Log(pdk.LogWarn, logPrefix+"could not schedule the first "+next+": "+err.Error())
	}
	return nil
}

func (p *plugin) OnCallback(req scheduler.SchedulerCallbackRequest) error {
	switch req.Payload {
	case "scan":
		_, err := startScan(false)
		return err
	case "publish":
		st, _ := loadState()
		if st.CompletedAt == 0 && !st.running(nowFn()) && st.ID != 0 {
			// A scan that never finished (tasks lost): publish what it gathered.
			return finishScan(st)
		}
		if st.CompletedAt != 0 {
			return publish(st)
		}
	}
	return nil
}

func (p *plugin) OnAction(req action.ActionRequest) (string, error) {
	switch req.Name {
	case actionScanNow:
		n, err := startScan(true)
		if err != nil {
			return "", err
		}
		perArtist := 20 // tenths of a second
		if configBool("includeLineups", true) {
			perArtist = 40
		}
		mins := (n*perArtist/10)/60 + 1
		took := fmt.Sprintf("about %d minutes", mins)
		if mins == 1 {
			took = "about a minute"
		}
		return fmt.Sprintf("Checking %d artists on MusicBrainz, one request at a time. This takes %s, longer when MusicBrainz is busy. "+
			"Results show in Cirque when it finishes; the server log shows progress.", n, took), nil
	case actionPublish:
		st, _ := loadState()
		if st.CompletedAt == 0 {
			return "No finished scan yet. Use Scan Now first.", nil
		}
		if err := publish(st); err != nil {
			return "", err
		}
		return "Results rebuilt with the current settings.", nil
	}
	return "", fmt.Errorf("unknown action %q", req.Name)
}

func (p *plugin) OnTaskExecute(req taskworker.TaskExecuteRequest) (string, error) {
	var job artistJob
	if err := json.Unmarshal(req.Payload, &job); err != nil {
		return "", fmt.Errorf("bad task: %w", err)
	}
	st, err := loadState()
	if err != nil || st.ID != job.Scan || st.CompletedAt != 0 {
		return "skipped: belongs to an older scan", nil
	}
	if job.Answers == nil {
		job.Answers = map[string]string{}
	}
	current = &lookups{answers: job.Answers, lastTry: req.Attempt > busyRetries}
	rec := checkArtist(job.Artist, releaseTypes(st.Singles))
	prev, hasPrev := loadRecord(job.Artist.ID)
	band := prev.Band
	if st.Lineups && rec.Error != errArtistNotFound && !current.waiting() {
		band = checkBand(job.Artist, prev.Band)
	}
	if current.busy {
		return "", fmt.Errorf("MusicBrainz is busy, %s will be tried again", job.Artist.Name)
	}
	if current.more {
		payload, err := json.Marshal(job)
		if err != nil {
			return "", err
		}
		if _, err := host.TaskEnqueue(queueName, payload); err != nil {
			return "", fmt.Errorf("queueing the next lookup for %s: %w", job.Artist.Name, err)
		}
		return "one answer in, more to ask", nil
	}
	if rec.Error != "" && rec.Error != errArtistNotFound {
		// Keep last week's answer rather than losing the artist over a passing failure.
		if hasPrev && prev.Error == "" {
			pdk.Log(pdk.LogWarn, fmt.Sprintf(logPrefix+"%s: %s (keeping the previous result)", job.Artist.Name, rec.Error))
			rec = prev
		}
	}
	rec.Band = band // a lineup can arrive even when the releases didn't
	if data, err := json.Marshal(rec); err == nil {
		if err := host.KVStoreSet(keyArtistPref+job.Artist.ID, data); err != nil {
			pdk.Log(pdk.LogError, logPrefix+"saving "+job.Artist.Name+": "+err.Error())
		}
	}
	st.Remaining--
	done := st.Total - st.Remaining
	if done%25 == 0 && st.Remaining > 0 {
		pdk.Log(pdk.LogInfo, fmt.Sprintf(logPrefix+"checked %d of %d artists", done, st.Total))
	}
	if st.Remaining <= 0 {
		return "artist checked, scan finished", finishScan(st)
	}
	saveState(st)
	return "artist checked", nil
}

// checkArtist reads the artist's release groups from MusicBrainz and marks the ones in the library.
func checkArtist(a scanArtist, types string) artistRecord {
	rec := artistRecord{ArtistID: a.ID, Name: a.Name, MBID: a.MBID, CheckedAt: nowFn().Unix()}
	owned, err := artistAlbums(a.ID, scanUser())
	if err != nil {
		rec.Error = "reading the library: " + err.Error()
		return rec
	}
	rec.Owned = len(owned)
	groups, err := fetchReleaseGroups(a.MBID, types)
	if err == errNotFound {
		rec.Error = errArtistNotFound
		return rec
	}
	if err != nil {
		rec.Error = err.Error()
		return rec
	}
	unmatched := markOwnedByTitle(groups, owned)
	for _, o := range unmatched {
		if o.ReleaseMBID == "" {
			continue
		}
		// Answers so far include the release list itself; the few it takes don't matter here.
		if len(current.answers) > maxLookups || current.waiting() {
			break
		}
		if rg, err := releaseGroupOf(o.ReleaseMBID); err == nil && rg != "" {
			markOwnedByID(groups, rg)
		}
	}
	rec.Groups = groups
	return rec
}

// checkBand reads the artist's members from MusicBrainz. A solo artist has none and never will, so
// they are only asked about once. When the lookup fails the previous answer is kept.
func checkBand(a scanArtist, prev *bandInfo) *bandInfo {
	if prev != nil && prev.Type == typePerson {
		return prev
	}
	b, err := fetchBand(a.MBID)
	if err == errLater {
		return prev
	}
	if err != nil {
		pdk.Log(pdk.LogWarn, fmt.Sprintf(logPrefix+"%s: reading the lineup: %s", a.Name, err))
		return prev
	}
	return b
}

// releaseTypes is the MusicBrainz primary-type filter for a scan.
func releaseTypes(singles bool) string {
	if singles {
		return "album|ep|single"
	}
	return "album|ep"
}

// startScan lists the library artists and queues one MusicBrainz check per artist.
func startScan(force bool) (int, error) {
	now := nowFn()
	if st, _ := loadState(); st.running(now) && !force && st.Revision == scanRevision {
		pdk.Log(pdk.LogInfo, logPrefix+"a scan is already running, not starting another")
		return st.Remaining, nil
	}
	user := scanUser()
	if user == "" {
		return 0, fmt.Errorf("no admin user found to read the library as")
	}
	artists, err := libraryArtists(user)
	if err != nil {
		return 0, fmt.Errorf("listing artists: %w", err)
	}
	minAlbums := int(configInt("minAlbums", 1))
	var withID []scanArtist
	noMbid := []ArtistRef{}
	for _, a := range artists {
		if a.AlbumCount < minAlbums || strings.EqualFold(a.MBID, variousArtistsMBID) {
			continue
		}
		if a.MBID == "" {
			noMbid = append(noMbid, ArtistRef{a.ID, a.Name})
			continue
		}
		// Navidrome can join several artist IDs with "; " or spaces; use the first.
		mbid := strings.FieldsFunc(a.MBID, func(r rune) bool { return r == ';' || r == ',' || r == ' ' })[0]
		withID = append(withID, scanArtist{ID: a.ID, Name: a.Name, MBID: mbid})
	}
	if n, err := host.TaskClearQueue(queueName); err == nil && n > 0 {
		pdk.Log(pdk.LogInfo, fmt.Sprintf(logPrefix+"dropped %d checks left from an earlier scan", n))
	}
	st := scanState{ID: now.UnixMilli(), StartedAt: now.UnixMilli(), Total: len(withID), Remaining: len(withID),
		Singles: configBool("includeSingles", false), Lineups: configBool("includeLineups", true), Revision: scanRevision}
	if err := saveJSON(keyScanArtists, withID); err != nil {
		return 0, err
	}
	if err := saveJSON(keyScanNoMbid, noMbid); err != nil {
		return 0, err
	}
	saveState(st)
	pdk.Log(pdk.LogInfo, fmt.Sprintf(logPrefix+"scan started: %d artists to check, %d without a MusicBrainz ID", len(withID), len(noMbid)))
	if len(withID) == 0 {
		return 0, finishScan(st)
	}
	for _, a := range withID {
		payload, _ := json.Marshal(artistJob{Scan: st.ID, Artist: a})
		if _, err := host.TaskEnqueue(queueName, payload); err != nil {
			return 0, fmt.Errorf("queueing %s: %w", a.Name, err)
		}
	}
	return len(withID), nil
}

// finishScan marks the scan complete, drops records of artists no longer in the library and publishes.
func finishScan(st scanState) error {
	st.CompletedAt = nowFn().UnixMilli()
	st.Remaining = 0
	saveState(st)
	var artists []scanArtist
	_ = loadJSON(keyScanArtists, &artists)
	keep := map[string]bool{}
	for _, a := range artists {
		keep[keyArtistPref+a.ID] = true
	}
	if keys, err := host.KVStoreList(keyArtistPref); err == nil {
		for _, k := range keys {
			if !keep[k] {
				_ = host.KVStoreDelete(k)
			}
		}
	}
	pdk.Log(pdk.LogInfo, fmt.Sprintf(logPrefix+"scan finished: %d artists checked in %s", st.Total,
		time.Duration(st.CompletedAt-st.StartedAt)*time.Millisecond))
	return publish(st)
}

// publish builds each user's payload from the stored records and writes it to their playlist.
func publish(st scanState) error {
	records := loadRecords()
	var noMbid []ArtistRef
	_ = loadJSON(keyScanNoMbid, &noMbid)
	opt := loadOptions()
	users, err := targetUsers()
	if err != nil {
		return err
	}
	var scanDone time.Time
	if st.CompletedAt != 0 {
		scanDone = time.UnixMilli(st.CompletedAt)
	}
	var failed []string
	for _, u := range users {
		var visible map[string]bool
		if arts, err := libraryArtists(u); err == nil {
			visible = map[string]bool{}
			for _, a := range arts {
				visible[a.ID] = true
			}
		} else {
			pdk.Log(pdk.LogWarn, logPrefix+"could not read "+u+"'s artists, skipping: "+err.Error())
			failed = append(failed, u)
			continue
		}
		var plays map[string]int
		if opt.WeightByPlays {
			plays = artistPlays(u)
		}
		p := buildPayload(records, noMbid, visible, plays, opt, scanDone, nowFn())
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}
		id, err := writePlaylist(u, data)
		if err != nil {
			pdk.Log(pdk.LogError, logPrefix+"writing "+u+"'s results: "+err.Error())
			failed = append(failed, u)
			continue
		}
		pdk.Log(pdk.LogInfo, fmt.Sprintf(logPrefix+"%s: %d new releases, %d missing albums from %d artists, %d lineup changes (%d KB, playlist %s)",
			u, p.Stats.NewReleases, p.Stats.MissingAlbums, p.Stats.ArtistsWithMissing, p.Stats.LineupChanges, len(data)/1024, id))
	}
	if len(failed) > 0 {
		return fmt.Errorf("could not publish for %s", strings.Join(failed, ", "))
	}
	return nil
}

func loadRecords() []artistRecord {
	var artists []scanArtist
	_ = loadJSON(keyScanArtists, &artists)
	keys := make([]string, 0, len(artists))
	for _, a := range artists {
		keys = append(keys, keyArtistPref+a.ID)
	}
	var out []artistRecord
	for i := 0; i < len(keys); i += 100 {
		end := min(i+100, len(keys))
		vals, err := host.KVStoreGetMany(keys[i:end])
		if err != nil {
			pdk.Log(pdk.LogWarn, logPrefix+"reading results: "+err.Error())
			continue
		}
		for _, k := range keys[i:end] {
			var r artistRecord
			if raw, ok := vals[k]; ok && json.Unmarshal(raw, &r) == nil {
				out = append(out, r)
			}
		}
	}
	return out
}

func loadRecord(artistID string) (artistRecord, bool) {
	var r artistRecord
	return r, loadJSON(keyArtistPref+artistID, &r) == nil && r.ArtistID != ""
}

func loadOptions() buildOptions {
	weeks := configInt("newWindowWeeks", 8)
	if weeks < 1 {
		weeks = 1
	}
	months := configInt("lineupMonths", 24)
	if months < 1 {
		months = 1
	}
	return buildOptions{
		Filter: typeFilter{
			EPs:          configBool("includeEPs", true),
			Singles:      configBool("includeSingles", false),
			Live:         configBool("includeLive", false),
			Compilations: configBool("includeCompilations", false),
			Other:        configBool("includeOther", false),
		},
		NewWindowDays: int(weeks) * 7,
		Upcoming:      configBool("includeUpcoming", true),
		WeightByPlays: configBool("weightByPlays", true),
		Lineups:       configBool("includeLineups", true),
		LineupMonths:  int(months),
	}
}

// targetUsers is the configured user list, or every user when it is blank.
func targetUsers() ([]string, error) {
	if raw := configString("users", ""); raw != "" {
		var out []string
		for _, u := range strings.Split(raw, ",") {
			if u = strings.TrimSpace(u); u != "" {
				out = append(out, u)
			}
		}
		return out, nil
	}
	all, err := host.UsersGetUsers()
	if err != nil {
		return nil, fmt.Errorf("listing users: %w", err)
	}
	out := make([]string, 0, len(all))
	for _, u := range all {
		out = append(out, u.UserName)
	}
	return out, nil
}

// scanUser is the account the library is read as during a scan: the first admin.
func scanUser() string {
	if admins, err := host.UsersGetAdmins(); err == nil && len(admins) > 0 {
		return admins[0].UserName
	}
	if users, err := targetUsers(); err == nil && len(users) > 0 {
		return users[0]
	}
	return ""
}

func loadState() (scanState, error) {
	var st scanState
	err := loadJSON(keyScan, &st)
	return st, err
}

func saveState(st scanState) {
	if err := saveJSON(keyScan, st); err != nil {
		pdk.Log(pdk.LogError, logPrefix+"saving scan state: "+err.Error())
	}
}

func loadJSON(key string, out any) error {
	raw, ok, err := host.KVStoreGet(key)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s not stored", key)
	}
	return json.Unmarshal(raw, out)
}

func saveJSON(key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return host.KVStoreSet(key, data)
}

func configString(key, def string) string {
	if v, ok := host.ConfigGet(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func configInt(key string, def int64) int64 {
	if v, ok := host.ConfigGetInt(key); ok {
		return v
	}
	return def
}

func configBool(key string, def bool) bool {
	if v, ok := host.ConfigGet(key); ok && v != "" {
		return v == "true"
	}
	return def
}

func main() {}
