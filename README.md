# Stream Treadmill

A Windows app that lets Twitch and Kick viewers redeem channel rewards to change the speed or incline of a
Bluetooth treadmill, with a web overlay for OBS showing speed, distance, incline, heart rate, calories and more.
On Twitch, bits, gifted subs and subscriptions can set off the same actions, and the app can answer chat commands.

- **Backend:** Go. Talks to the treadmill over Bluetooth LE using the standard Fitness Machine Service (FTMS),
  listens for redemptions, and serves a local web server on `127.0.0.1:47821`.
- **Frontend:** React + TypeScript, built with Vite (Node). One build produces the control panel and the overlay.
- **Shell:** [Wails](https://wails.io), which puts the control panel in a native window (WebView2) inside a single `.exe`.

## Screenshots

The overlay as a Browser source in OBS (the page itself is transparent; the backdrop here stands in for the stream):

![Stream overlay with speed, distance, incline, heart rate, calories and time, a distance goal, the top viewers and viewer action alerts](docs/screenshots/stream-overlay.png)

The Dashboard:

![Dashboard tab with live readings and manual belt controls](docs/screenshots/dashboard.png)

| Actions | Overlay |
| --- | --- |
| ![Actions tab, editing a viewer reward](docs/screenshots/actions.png) | ![Overlay tab with its live preview](docs/screenshots/overlay-tab.png) |
| **Programs** | **History** |
| ![Programs tab with an interval workout](docs/screenshots/programs.png) | ![History tab with weekly distance and records](docs/screenshots/history.png) |

Taken with the simulated treadmill and sample data.

## Build

Requirements: Go 1.26+, Node 22+, and on Windows the WebView2 runtime (preinstalled on Windows 10/11). This also
cross-compiles from Linux or macOS.

```sh
cd frontend && npm install && npm run build && cd ..
GOOS=windows GOARCH=amd64 go build -tags desktop,production \
  -ldflags "-s -w -H windowsgui -X github.com/danotchuuy/stream-treadmill/internal/diag.Version=v0.0.0" \
  -o StreamTreadmill.exe .
```

The icon and Windows manifest come from the committed `rsrc_windows_amd64.syso`, and the notification area icon from
`build/windows/icon.ico`. To change the icon, edit `build/appicon.svg`, export it to `build/appicon.png` (1024 px),
and run `go run ./cmd/mkwinres`, which writes both. `wails build` is not
used: it generates its own resource file, which collides with this one.

## Develop

```sh
cd frontend && npm install && npm run build && cd ..
go run ./cmd/headless          # backend + UI at http://127.0.0.1:47821, no desktop window
cd frontend && npm run dev     # optional: hot-reloading UI, proxied to the backend
go test ./...
```

The Devices tab has a **simulated treadmill**, so everything except real Bluetooth can be tried without hardware.

## Setup

1. **Treadmill:** Devices → Scan → Connect. The treadmill must support Bluetooth FTMS and must not be connected to
   another app or phone. A separate Bluetooth heart rate strap is optional; otherwise the treadmill's own heart rate
   reading is used when it reports one.
2. **Twitch:** register an application at <https://dev.twitch.tv/console/apps> with client type **Public** and
   OAuth redirect URL `https://localhost`, paste its Client ID on the Platforms tab, and enter the code shown. Twitch
   requires a redirect URL on every application, but the app signs in with a device code and never uses it. Channel
   points require Affiliate or Partner.
3. **Kick:** create an app in Kick's developer settings with redirect URL `http://localhost:47821/api/kick/callback`
   and the user-read and channel-rewards read/write scopes, then paste its Client ID and Secret.
4. **Actions:** edit the actions, save, and press **Create reward** for each platform. The app keeps a reward it
   created in step with the action: it is shown to viewers only while it would work (viewer control on, action
   enabled, treadmill connected and not already at that limit), its cooldown is set on Twitch, and it is refunded
   automatically when an action is refused. All of them are hidden when the app closes. Rewards you create by hand
   also work if the title matches the action name, but are not refunded on Twitch. On Twitch each action can also
   be set off by a cheer of at least so many bits, by so many gifted subs at once, by any subscription, by an
   incoming raid of at least so many viewers, or by a hype train reaching a given level (once per train). For bits,
   gifts and raids the action with the highest threshold the amount reaches is the one that runs. These follow the
   same safety rules as rewards but cannot be refunded.
5. **OBS:** add a Browser source pointing at `http://127.0.0.1:47821/overlay`. The Overlay tab chooses what it shows
   (speed, pace, session distance, incline, climb, heart rate, calories, moving time, lifetime distance) and how it
   looks (layout, font, size, colours, opacity, corners, spacing, plus optional custom CSS), with a live preview. The
   **Overlay shown/hidden** switch at the top of the app (also a keyboard shortcut) fades the overlay off the stream
   and back without touching OBS; its sounds keep playing while it is hidden. It
   can also announce each viewer action with a countdown until a timed one is undone, show a progress bar towards a
   distance goal, colour the heart rate by zone, show the running program and a leaderboard of the viewers with the
   most actions, and play a sound with each alert (rising when it gets harder, falling when easier). Each action
   can have its own sound instead, chosen on the Actions tab: a built-in one, or an .mp3, .wav or .ogg file you
   add. OBS updates when you save.
6. **Settings:** enter your weight (for the calorie estimate) and maximum heart rate (for the zones), and
   optionally a heart rate limit, start with Windows, keep running in the notification area, system-wide keyboard
   shortcuts, and a sound in the app itself when a viewer action lands. "Backup" saves or restores everything except
   the sign-ins as one file.
7. **Programs** (optional): timed workouts made of steps with a duration and a speed (and optionally an incline),
   run for a number of rounds. A program never starts the belt; its clock runs only while the belt moves, so Pause
   pauses it and Stop ends it. Timed viewer rewards ride on top of the current step. The **Cool down** button on
   the Dashboard (also a keyboard shortcut) steps the speed down to an end speed, and the incline to level, over a
   few minutes with viewer rewards hidden, then stops the belt; its length, end speed and whether it stops are set
   on the Programs tab.
8. **Strava** (optional): Strava gives each member one API application. Create yours at
   <https://www.strava.com/settings/api> with Authorization Callback Domain `localhost`, paste its Client ID and
   Client Secret on the Platforms tab and approve the app. Finished sessions can then be uploaded from the History
   tab, or by themselves when that option is on. The app asks only for permission to upload activities.
9. Turn **Viewer control** on when you are ready. It is off every time the app starts.

**Chat commands** (Twitch, off by default; Platforms tab): `!treadmill`, `!speed`, `!incline`, `!pace`, `!distance`
(also `!miles`, `!km`), `!calories`, `!heartrate` (also `!hr`), `!top`. Replies come from your own account, at most once
every ten seconds per command. Two further options post announcements the same way: one line whenever a viewer
changes the treadmill, and one for each whole mile or kilometre, the distance goal and a new longest session.

**Trigger links:** every action has a link, copied from the Actions tab, that runs it when another program on the
same PC fetches it, for example Streamer.bot's "Fetch URL", a Mix It Up web request, or a Stream Deck "Website" key
set to a background GET request:
`http://127.0.0.1:47821/api/trigger/<action id>?key=<your key>&user=<name>`. `user` is optional and names who set
it off. A link follows the same rules as a viewer reward (viewer control on, cooldowns, safety limits, never starts
the belt). The key is a secret made on first start; "Make a new key" on the Actions tab retires all old links.

**AI assistant access** (off by default; Settings tab): the app contains an MCP server at
`http://127.0.0.1:47821/mcp` so that an AI assistant on the same PC, such as Claude, can read the live readings and
change settings for you (overlay, actions, programs, cool-down, chat, shortcuts, test mode). For Claude Code:
`claude mcp add --transport http stream-treadmill http://127.0.0.1:47821/mcp`. It has four tools: `get_guide`,
`get_status`, `get_settings` and `update_settings`. It cannot start, stop or change the belt, set off an action,
switch viewer control, or see sign-ins, and it cannot change the safety limits unless you tick "Also let it change
the safety limits". Its changes show in the Activity list as "assistant". `http://127.0.0.1:47821/api/guide`
describes, in plain text, what an assistant can do and the safety systems; it is what `get_guide` returns.

A Twitch sign-in made before version 0.3.0 lacks some permissions (bits, subscriptions and chat came in 0.2.0, hype
trains in 0.3.0). Rewards keep working; the Platforms tab says to disconnect and connect again to enable the rest.

## Stream Deck plugin

`streamdeck/` holds a plugin for Elgato Stream Deck (software 7.1 or newer). Install it by double-clicking
`com.danotchuuy.stream-treadmill.streamDeckPlugin` from a release; to update, do the same with the newer file and
Stream Deck replaces the old version, keeping your keys. It needs the desktop app running, and app version
0.1.6 or newer (0.2.0 for the Calories key).

| Key | What it does |
| --- | --- |
| Start / Pause | Shows the belt speed; a press pauses a moving belt or starts (resumes) a halted one |
| Pause, Stop | Separate belt controls, dimmed when they would do nothing |
| Speed Dial, Incline Dial | Stream Deck + dials: turn to change, with the value and a bar on the touch strip. Pressing the speed dial starts or pauses the belt |
| Speed Up / Down, Incline Up / Down | One step per press (step size is set per key), inside the safety limits |
| Viewer Control | Toggles viewer redemptions and shows ON or OFF |
| Show / Hide Overlay | Hides the stream overlay or shows it again, and shows ON or OFF (app 0.6.3 or newer) |
| Show Speed, Incline, Heart Rate, Distance, Moving Time, Calories, Pace | Live readouts |

A key flashes its alert symbol when the app refuses a press, for example at a safety limit. When the desktop app is
closed, keys show "app closed".

To build it: `cd streamdeck && npm install && npm run pack` (output in `streamdeck/dist/`). `npm run mock` runs the
plugin against a stand-in for the Stream Deck software, for development without the hardware.

## Safety

Someone is standing on the machine, so the app is conservative:

- Every command, from a viewer or from the manual buttons, is clamped to the limits in Settings and to the range
  the treadmill itself reports.
- Viewers can never start a stopped belt, and there is no viewer action that stops it. Viewer actions only run while
  the belt is moving.
- Start is the only thing that sets a halted belt in motion: speed changes are refused while it is paused, stopped
  or still slowing down.
- Viewer control is off at start-up; turning it off cancels pending timed undos and leaves the treadmill as it is.
- A global gap between viewer actions plus a per-action cooldown prevent pile-ups. Refused redemptions are refunded
  where the platform allows it.
- Redemptions that were already waiting on Kick when the app connected are ignored rather than replayed.
- With a heart rate limit set, once your heart rate has been at or above it for five seconds, viewers cannot raise
  the speed or incline (those rewards are hidden and refused) and timed effects that made it harder are undone
  early. This clears when it has stayed five beats under the limit for twenty seconds. Your own controls are exempt.
- The local API accepts requests only from the app's own pages (origin and host checks), so other websites open in
  your browser cannot move the treadmill.

Keep the treadmill's safety key attached. The physical controls always work alongside the app.

## How it fits together

| Path | What it does |
| --- | --- |
| `main.go` | Wails desktop entry point |
| `cmd/headless` | Same backend without the window |
| `internal/ftms` | FTMS and heart rate packet encoding/decoding |
| `internal/treadmill` | Bluetooth devices and the simulator |
| `internal/core` | Live state, action engine, safety rules |
| `internal/twitch` | Device-code sign-in and EventSub WebSocket |
| `internal/kick` | OAuth + PKCE sign-in and redemption polling |
| `internal/history` | Past sessions (`history.json`), records and streaks, CSV and TCX export |
| `internal/strava` | Strava sign-in (OAuth) and activity upload |
| `internal/autostart` | Start with Windows (per-user Run registry key) |
| `internal/hotkey` | System-wide keyboard shortcuts (Windows `RegisterHotKey`) |
| `internal/server` | Local HTTP API, live state stream (SSE), static pages |
| `frontend` | Control panel (`index.html`) and overlay (`overlay.html`) |
| `streamdeck` | Stream Deck plugin (Node, Elgato SDK) |

Notes:

- Kick only delivers events to public webhooks, which a desktop app cannot receive. The app polls Kick's pending
  redemptions every 3 seconds instead, so Kick rewards must use the request queue (not "skip queue"), and Kick
  redemptions show a viewer ID rather than a username.
- The app checks this repository's GitHub releases at start-up and every six hours and offers "Install and restart"
  when a newer one exists. It never installs on its own, and it rejects a download that does not match the SHA-256
  digest GitHub publishes for the asset. Builds are not code-signed. For the updater to see a release, tag it
  `vX.Y.Z`, attach the build as `StreamTreadmill.exe`, and build with
  `-ldflags "-X github.com/danotchuuy/stream-treadmill/internal/diag.Version=vX.Y.Z"`.
- The last treadmill and heart rate monitor are remembered. "Reconnect" on the Dashboard or Devices tab finds them
  by name without a manual scan (phones change their Bluetooth address every few minutes), and an option on the
  Devices tab reconnects both when the app starts.
- Distance is tracked two ways: the session distance, cleared by "Reset session" on the Dashboard, and a lifetime
  total that is saved every 30 seconds and survives restarts (reset under Settings). Walking on the simulated
  treadmill does not count towards the total.
- **UREVO mode** (Devices tab) connects to a UREVO treadmill with UREVO's own protocol instead of the standard
  FTMS one. It adds control of the light strip (one colour, rainbow, colour gradient, follow the belt) and the key
  beep on the Dashboard, and actions of the type "Set the lights to", so a reward can turn the treadmill red for a
  minute. It was worked out from a URTM064 and has not been tried on other models; the standard connection keeps
  working for any FTMS treadmill. A treadmill speaks one protocol per connection, so change the setting while
  disconnected.
- **Test mode** (Settings) is for trying things on the real treadmill: while it is on, what you walk is not added
  to the lifetime distance, records, streaks or History charts and is not uploaded to Strava by itself. The
  sessions still appear in the History list, marked "test".
- A session runs from the first step to "Reset session" or to the app closing. Sessions of 50 m or more are kept in
  `history.json` beside the config (saved every 30 seconds while walking) and listed on the History tab, which can
  export them as CSV. A reading every 15 seconds of walking is kept per session in `sessions/<id>.json` for the
  History tab's charts and for the per-session TCX activity file, which Garmin Connect and most training sites
  accept as an upload. The same file is what goes to Strava, filed as a walk or a run on a treadmill.
- Automatic Strava uploads cover sessions that began after the option was turned on. A session that ended by
  closing the app is uploaded the next time the app starts, looking back at most a week. Simulated sessions are
  never uploaded automatically, and a session Strava already has counts as uploaded.
- The History tab shows personal bests (longest session, longest time moving, best day and week, most climb and
  calories) and the current and best day streak, over real sessions only. Passing the longest session's distance
  shows a "New record" alert on the overlay, and reaching the distance goal shows one too.
- When a Bluetooth connection drops, the app reconnects by itself: after 2, 5, 10 and 15 seconds, then every 30,
  for about twenty minutes. Disconnecting by hand, or the option on the Devices tab, stops it. Reconnecting never
  moves the belt.
- Calories use the treadmill's own count when it reports one. Otherwise, or when told to in Settings, they are
  estimated from speed, incline and body weight with the ACSM walking and running equations. Climb is distance
  times incline, counting uphill only.
- Bits, subscription and chat features are Twitch-only: Kick offers those events only through public webhooks.
- With "keep running in the notification area" on, closing the window hides it and the tray icon brings it back;
  starting the app a second time also just shows the running one.
- Settings → Diagnostics shows a log of every Bluetooth, Twitch and Kick step (also saved as `diagnostics.log` beside
  the config, and served at `GET /api/diagnostics`). It holds device names and addresses and channel names, but no
  tokens or sign-in codes.
- `third_party/tinygo-bluetooth` is tinygo.org/x/bluetooth with one patch: on Windows it passes the random address
  type when connecting, which phones and watches need.
- Settings and sign-in tokens are stored unencrypted in `%APPDATA%\StreamTreadmill\config.json`.
