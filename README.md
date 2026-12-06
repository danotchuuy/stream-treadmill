# Stream Treadmill

A Windows app that lets Twitch and Kick viewers redeem channel rewards to change the speed or incline of a
Bluetooth treadmill, with a web overlay for OBS showing speed, distance, incline and heart rate.

- **Backend:** Go. Talks to the treadmill over Bluetooth LE using the standard Fitness Machine Service (FTMS),
  listens for redemptions, and serves a local web server on `127.0.0.1:47821`.
- **Frontend:** React + TypeScript, built with Vite (Node). One build produces the control panel and the overlay.
- **Shell:** [Wails](https://wails.io), which puts the control panel in a native window (WebView2) inside a single `.exe`.

## Build

Requirements: Go 1.26+, Node 22+, and on Windows the WebView2 runtime (preinstalled on Windows 10/11). This also
cross-compiles from Linux or macOS.

```sh
cd frontend && npm install && npm run build && cd ..
GOOS=windows GOARCH=amd64 go build -tags desktop,production \
  -ldflags "-s -w -H windowsgui -X github.com/danotchuuy/stream-treadmill/internal/diag.Version=v0.0.0" \
  -o StreamTreadmill.exe .
```

The icon and Windows manifest come from the committed `rsrc_windows_amd64.syso`. To change the icon, edit
`build/appicon.svg`, export it to `build/appicon.png` (1024 px), and run `go run ./cmd/mkwinres`. `wails build` is not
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
   automatically when an action is refused. All of them are hidden when the app closes. Rewards you create by hand also work if the title matches the
   action name, but are not refunded on Twitch.
5. **OBS:** add a Browser source pointing at `http://127.0.0.1:47821/overlay`. The Overlay tab chooses what it shows
   (speed, session distance, incline, heart rate, moving time, lifetime distance) and how it looks (layout, font,
   size, colours, opacity, corners, spacing, plus optional custom CSS), with a live preview. OBS updates when you save.
6. Turn **Viewer control** on when you are ready. It is off every time the app starts.

## Stream Deck plugin

`streamdeck/` holds a plugin for Elgato Stream Deck (software 7.1 or newer). Install it by double-clicking
`com.danotchuuy.stream-treadmill.streamDeckPlugin` from a release. It needs the desktop app running, and app version
0.1.6 or newer.

| Key | What it does |
| --- | --- |
| Start / Pause | Shows the belt speed; a press pauses a moving belt or starts (resumes) a halted one |
| Pause, Stop | Separate belt controls, dimmed when they would do nothing |
| Speed Dial, Incline Dial | Stream Deck + dials: turn to change, with the value and a bar on the touch strip. Pressing the speed dial starts or pauses the belt |
| Speed Up / Down, Incline Up / Down | One step per press (step size is set per key), inside the safety limits |
| Viewer Control | Toggles viewer redemptions and shows ON or OFF |
| Show Speed, Incline, Heart Rate, Distance, Moving Time | Live readouts |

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
- Distance is tracked two ways: the session distance, cleared by "Reset session distance and time" on the Dashboard,
  and a lifetime total that is saved every 30 seconds and survives restarts (reset under Settings). Walking on the
  simulated treadmill does not count towards the total.
- Settings → Diagnostics shows a log of every Bluetooth, Twitch and Kick step (also saved as `diagnostics.log` beside
  the config, and served at `GET /api/diagnostics`). It holds device names and addresses and channel names, but no
  tokens or sign-in codes.
- `third_party/tinygo-bluetooth` is tinygo.org/x/bluetooth with one patch: on Windows it passes the random address
  type when connecting, which phones and watches need.
- Settings and sign-in tokens are stored unencrypted in `%APPDATA%\StreamTreadmill\config.json`.
