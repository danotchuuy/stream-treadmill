# Stream Treadmill

A Windows app that lets Twitch and Kick viewers redeem channel rewards to change the speed or incline of a
Bluetooth treadmill, with a web overlay for OBS showing speed, distance, incline and heart rate.

- **Backend:** Go. Talks to the treadmill over Bluetooth LE using the standard Fitness Machine Service (FTMS),
  listens for redemptions, and serves a local web server on `127.0.0.1:47821`.
- **Frontend:** React + TypeScript, built with Vite (Node). One build produces the control panel and the overlay.
- **Shell:** [Wails](https://wails.io), which puts the control panel in a native window (WebView2) inside a single `.exe`.

## Build

Requirements: Go 1.26+, Node 22+, and on Windows the WebView2 runtime (preinstalled on Windows 10/11).

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@latest
wails build            # -> build/bin/StreamTreadmill.exe
```

Without the Wails CLI (this also cross-compiles from Linux or macOS):

```sh
cd frontend && npm install && npm run build && cd ..
GOOS=windows GOARCH=amd64 go build -tags desktop,production -ldflags "-s -w -H windowsgui" -o StreamTreadmill.exe .
```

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
4. **Actions:** edit the actions, save, and press **Create reward** for each platform. A reward the app created can be
   refunded automatically when an action is refused. Rewards you create by hand also work if the title matches the
   action name, but are not refunded on Twitch.
5. **OBS:** add a Browser source pointing at `http://127.0.0.1:47821/overlay` (about 840 × 120; add `?layout=column`
   for a vertical stack).
6. Turn **Viewer control** on when you are ready. It is off every time the app starts.

## Safety

Someone is standing on the machine, so the app is conservative:

- Every command, from a viewer or from the manual buttons, is clamped to the limits in Settings and to the range
  the treadmill itself reports.
- Viewers can never start a stopped belt, and there is no viewer action that stops it.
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

Notes:

- Kick only delivers events to public webhooks, which a desktop app cannot receive. The app polls Kick's pending
  redemptions every 3 seconds instead, so Kick rewards must use the request queue (not "skip queue"), and Kick
  redemptions show a viewer ID rather than a username.
- Settings → Diagnostics shows a log of every Bluetooth, Twitch and Kick step (also saved as `diagnostics.log` beside
  the config, and served at `GET /api/diagnostics`). It holds device names and addresses and channel names, but no
  tokens or sign-in codes.
- `third_party/tinygo-bluetooth` is tinygo.org/x/bluetooth with one patch: on Windows it passes the random address
  type when connecting, which phones and watches need.
- Settings and sign-in tokens are stored unencrypted in `%APPDATA%\StreamTreadmill\config.json`.
