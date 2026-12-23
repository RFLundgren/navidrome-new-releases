# New Releases for Navidrome

**Find the albums you're missing, and hear about new ones, from the artists already in your library.**

New Releases is a Navidrome plugin. Once a week it asks [MusicBrainz](https://musicbrainz.org) which albums and EPs each artist in your library has released. Then it builds three lists for every user:

- **Missing albums**: albums and EPs by your artists that aren't in your library, artist by artist, with your most-played artists first.
- **New from your artists**: everything they've released in the last 8 weeks, plus announced albums with a future date.
- **Lineup changes**: who joined or left the bands in your library in the last two years, and who MusicBrainz lists in the band now.

Where you see them, with cover art from the Cover Art Archive:

| | New from your artists | Missing albums | Latest (new releases and lineup changes) |
|---|---|---|---|
| [Cirque](https://github.com/RFLundgren/Cirque_Release) for Android phones and tablets | Home, from 0.1.219 | Artist pages, from 0.1.219 | Artist pages, from 0.1.220 |
| [Cirque Desktop](https://github.com/RFLundgren/Cirque_Desktop_Release) for Windows | Home, from 1.0.43 | Artist pages, from 1.0.43 | Artist pages, from 1.0.44 |
| [navidrome_experimental](https://github.com/RFLundgren/navidrome_experimental) web interface (`:develop`, December 2026 or later) | | | Artist pages |

A playlist can only hold songs you own, so the lists aren't playlists. Like [Pulse](https://github.com/RFLundgren/pulse), the plugin keeps a `Releases-Data` playlist for each user and stores the results as JSON in its comment. Other Subsonic apps just see an empty playlist.

## Privacy

Only MusicBrainz artist and release IDs are sent to musicbrainz.org. No audio, file names, play history or user names leave your server. Requests go out at most one a second, as MusicBrainz asks, with a User-Agent that names this plugin.

## Requirements

- Navidrome with plugins enabled, recent enough to have plugin task queues and actions. The `navidrome_experimental` `:develop` image has both.
- Artists tagged with MusicBrainz artist IDs (`MUSICBRAINZ_ARTISTID` / `MUSICBRAINZ_ALBUMARTISTID`), which MusicBrainz Picard and beets write for you. Artists without an ID are skipped, and the results list them so you know which ones to tag.

## How it works

1. **Weekly scan** (Sundays at 03:00 server time, and about 20 seconds after you first enable it). The plugin lists the album artists in your library and queues background checks for each artist, one MusicBrainz request at a time.
2. **Each check** reads the artist's albums and EPs from MusicBrainz and compares them with the albums you have. Only release groups with at least one official release count, so bootlegs (hundreds of them for some artists) are left out.
   - An album counts as owned if its title matches after edition notes are removed, so `OK Computer (Collector's Edition)` and `OK Computer [2017 Remaster]` both match `OK Computer`.
   - If a title matches nothing but the album is tagged with a MusicBrainz release ID, the plugin looks up that release's release group once and remembers the answer.
3. **When the last artist is done**, it builds each user's results and writes them to that user's `Releases-Data` playlist. Users only get artists from libraries they can see.
4. **Every morning** (04:30) it rebuilds the results from the stored scan. No MusicBrainz requests are made, but the 8-week window moves on and upcoming albums become released ones.

The scan takes about four seconds per artist: roughly 25 to 30 minutes for 400 artists, longer when MusicBrainz is busy. It answers "busy" often at peak times. The plugin then carries on with other artists and tries that one again after 20 seconds, and up to six more times over the next 40 minutes. The server log shows each of these as "Task execution failed", which is normal. Results show when the whole scan has finished. If an artist can't be checked this week, last week's answer is kept.

## Installation

The plugin is one file, `new-releases.ndp`. These steps copy it to the server, switch it on and run the first scan.

### 1. Copy the plugin to the server

Download `new-releases.ndp` from the [latest release](https://github.com/RFLundgren/navidrome-new-releases/releases/latest) and put it in your Navidrome plugins folder (for a Docker install, the `plugins` folder inside your data volume). Keep the file name `new-releases.ndp`: Navidrome uses it as the plugin's ID, so a renamed copy becomes a separate plugin with its own stored results.

With plugin auto-reload on, Navidrome picks the file up within a few seconds. If you have auto-reload off, restart Navidrome.

When you copy a newer version over an old one later, Navidrome unloads the plugin and you need to click **Enable** on its page again. Your settings and stored results are kept. Don't delete the old file first: that deletes both.

After updating from 0.1.0, one scan starts by itself to fetch the lineups.

### 2. Enable it and give it permissions

1. Open Navidrome in your browser and sign in as an admin.
2. Click the **person icon** at the top right, then **Plugins**.
3. Click **New Releases** in the list to open its page.
4. In the **Users Permission** section, turn on **Allow all users**. Or leave it off and pick each user who should get results under **Selected users**, including your admin account, since the library is read as the admin.
5. Click **Enable** at the top of the page. (It stays greyed out with "Select users before enabling" until step 4 is done.)

### 3. Choose settings (optional)

On the same page, under **Configuration**:

| Setting | Default | What it does |
|---|---|---|
| Users | blank (everyone) | Comma-separated usernames who get results. |
| Weekly Scan Schedule | `0 3 * * 0` | When the weekly scan runs, as a cron expression in the server's time zone. `0 3 * * 0` is Sundays at 03:00. |
| New Releases Window (weeks) | 8 | How far back "New from your artists" looks. |
| Minimum Albums Owned | 1 | Only check artists you have at least this many albums by. Set it to 2 to skip artists you only have one album by. |
| Include EPs | on | |
| Include Singles | off | Switching this on starts a new scan, because singles are only fetched when it is on. |
| Include Live Albums | off | |
| Include Compilations | off | Best-ofs and other compilations. |
| Include Other Types | off | Soundtracks, remix albums, DJ mixes, demos, interviews and spoken word. |
| Include Upcoming Releases | on | Show announced albums with a future date. |
| Include Lineup Changes | on | Look up who is in each band. Adds one MusicBrainz request per artist. Switching it on starts a new scan. |
| Lineup Changes Window (months) | 24 | How far back lineup changes go. |
| Most-Played Artists First | on | Sort artists by how much each user plays them. |

Click **Save**. Saving reloads the plugin. Changes to anything except Include Singles and Include Lineup Changes show up within a minute, without a new scan.

### 4. Run the first scan

The first scan starts on its own about 20 seconds after the plugin is enabled. To start one yourself, click **Scan Now** in the **Actions** section of the plugin page. **Rebuild Results** rebuilds the lists from the last scan without asking MusicBrainz again.

To watch progress on a Docker install, run:

```
docker logs -f navidrome 2>&1 | grep "New Releases"
```

If your container has another name, use that instead of `navidrome`. You'll see `scan started: 412 artists to check`, a line every 25 artists, then one line per user such as `richard: 14 new releases, 230 missing albums from 96 artists`. Press **Ctrl+C** to stop watching.

## Results format (for client apps)

Each user's results are in the `comment` of their own playlist named **`Releases-Data`**. Find it with `getPlaylists`, take the one the user owns, and read `comment` from `getPlaylist?id=...`. It is replaced after every scan and every morning.

```json
{
  "version": 1,
  "generatedAt": "2026-12-18T04:30:00Z",
  "scanCompletedAt": "2026-12-14T03:12:41Z",
  "newWindowDays": 56,
  "newReleases": [
    {
      "artistId": "3f2a...", "artistName": "Radiohead", "artistMbid": "a74b1b7f-71a5-4011-9441-d0b5e4122711",
      "releaseGroupMbid": "…", "title": "…", "type": "Album", "releaseDate": "2027-01-23",
      "coverArtUrl": "https://coverartarchive.org/release-group/…/front-250",
      "musicBrainzUrl": "https://musicbrainz.org/release-group/…",
      "upcoming": true, "owned": false, "artistPlays": 312
    }
  ],
  "missingByArtist": [
    {
      "artistId": "3f2a...", "artistName": "Radiohead", "artistMbid": "a74b1b7f-…",
      "ownedAlbumCount": 4, "artistPlays": 312,
      "missing": [
        { "releaseGroupMbid": "…", "title": "Pablo Honey", "type": "Album", "releaseDate": "1993-02-22",
          "coverArtUrl": "…", "musicBrainzUrl": "…" }
      ]
    }
  ],
  "lineups": [
    {
      "artistId": "…", "artistName": "Battle Beast", "artistMbid": "…",
      "changes": [
        { "kind": "joined", "date": "2025-12-16", "name": "Marina La Torraca", "roles": ["lead vocals"] },
        { "kind": "left", "date": "2025-12-15", "name": "Noora Louhimo", "roles": ["lead vocals"] }
      ],
      "current": [ { "name": "Marina La Torraca", "roles": ["lead vocals"], "since": "2025-12-16" } ],
      "musicBrainzUrl": "https://musicbrainz.org/artist/…/relationships"
    }
  ],
  "artistsWithoutMbid": [ { "artistId": "…", "artistName": "…" } ],
  "artistsNotFound": [ { "artistId": "…", "artistName": "…" } ],
  "stats": { "artistsChecked": 412, "artistsWithMissing": 96, "missingAlbums": 230, "newReleases": 14, "lineupChanges": 9 }
}
```

| Field | Meaning |
|---|---|
| `version` | Format version. New fields can appear without a bump; a bump means a breaking change. |
| `generatedAt` | When this JSON was written (UTC). |
| `scanCompletedAt` | When the MusicBrainz scan behind it finished (UTC). |
| `newWindowDays` | How far back `newReleases` looks. |
| `newReleases` | Releases in the window and announced future ones, newest date first. `upcoming` is true for a future date, `owned` is true when it's already in the library, so a client can offer to play it. |
| `missingByArtist` | Artists with at least one album or EP not in the library. Sorted by `artistPlays` (the user's plays, when Most-Played Artists First is on), then by name. `missing` is oldest first. Future releases are not listed here. |
| `lineups` | Since 0.2.0, and left out when empty. Only bands with a change inside the window, most recent first. `changes` is newest first; `kind` is `joined`, `left` or `disbanded` (no `name`), and clients should ignore kinds they don't know. `left` only means the membership ended: MusicBrainz doesn't say why, and it can be a death, so word it neutrally. `current` is who MusicBrainz lists now, which can be incomplete. `roles` and `since` may be missing, and dates can be `YYYY`. |
| `artistId` | The Navidrome artist ID, for linking to the artist page (`getArtist`). |
| `type` | MusicBrainz primary type: `Album`, `EP` or `Single`. `secondaryTypes` (when present) lists `Live`, `Compilation`, `Soundtrack` and so on. |
| `releaseDate` | First release date: `YYYY-MM-DD`, `YYYY-MM` or `YYYY`, or missing when MusicBrainz has none. |
| `coverArtUrl` | Cover Art Archive front image, 250 px. Swap `front-250` for `front-500` or `front-1200` for larger. It returns 404 when there is no art, so show a placeholder. |
| `artistsWithoutMbid` | Artists that were skipped because they have no MusicBrainz ID in the tags. |
| `artistsNotFound` | Artists whose MusicBrainz ID MusicBrainz doesn't know (often a typo or a merged artist). |

## Troubleshooting

- **No `Releases-Data` playlist after a scan.** Check the Users Permission section on the plugin page (step 2, point 4), then look at the log for `could not publish`.
- **An artist is missing from the results.** They need a MusicBrainz artist ID in the tags, and at least as many albums as Minimum Albums Owned. Artists without an ID are listed in `artistsWithoutMbid`.
- **An album you own shows as missing.** Its title in your tags is too different from MusicBrainz's. Tag it with Picard (which writes the release ID) and the next scan will match it.
- **The scan is slow or the log shows retries.** MusicBrainz is busy. The plugin waits and retries, and keeps last week's answer for any artist it couldn't check.

## Release notes

### 0.2.1

- **Fixed: artists missing from the results when MusicBrainz was busy.** Requests are now really spaced out, using the server's task queue, and an artist MusicBrainz was too busy to answer for is tried up to seven more times. The scan is slower than before because of this.
- When an artist still can't be checked, last week's answer is kept.

### 0.2.0

- **Lineup changes:** who joined or left each band, and who MusicBrainz lists in it now. Two new settings: Include Lineup Changes and Lineup Changes Window.
- Albums announced with only a year now count as upcoming.

### 0.1.0

- First release: missing albums and new releases from MusicBrainz.

## Building from source

Needs Go and [TinyGo](https://tinygo.org) 0.41.1. The `go.mod` replace expects a `navidrome-experimental` checkout next to this folder.

```powershell
tinygo build -opt=2 -scheduler=none -no-debug -target wasip1 -buildmode=c-shared -o plugin.wasm .
Compress-Archive -Path manifest.json, plugin.wasm -DestinationPath new-releases.zip -Force; Move-Item new-releases.zip new-releases.ndp -Force
```

Run the tests with `go test ./...`. `NR_LIVE=1 go test -run Live ./...` also checks the lookups against the real MusicBrainz.

## License

GPL-3.0, like Navidrome.
