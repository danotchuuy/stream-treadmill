import { KeyboardEvent, useEffect, useRef, useState } from "react";
import {
  api,
  apiUrl,
  openExternal,
  fetchDiagnostics,
  UpdateStatus,
  Config,
  distanceUnit,
  fromUserSpeed,
  fromUserWeight,
  Limits,
  Profile,
  speedUnit,
  toUserDistance,
  toUserSpeed,
  toUserWeight,
  Units,
  weightUnit,
} from "../api";
import { Card, Num, TabProps } from "./shared";

const hotkeyLabels: Record<string, string> = {
  start: "Start or resume the belt",
  pause: "Pause the belt",
  stop: "Stop the belt",
  speedUp: "Speed up one step",
  speedDown: "Slow down one step",
  inclineUp: "Raise the incline one step",
  inclineDown: "Lower the incline one step",
  viewerControl: "Turn viewer control on or off",
  cooldown: "Start the cool-down",
  overlay: "Show or hide the overlay",
};

/** The key part of a combination, from a keyboard event; "" if unsupported. */
function keyName(code: string): string {
  const arrows: Record<string, string> = { ArrowUp: "Up", ArrowDown: "Down", ArrowLeft: "Left", ArrowRight: "Right" };
  if (/^Key[A-Z]$/.test(code)) return code.slice(3);
  if (/^Digit[0-9]$/.test(code)) return code.slice(5);
  if (/^F([1-9]|1[0-9]|2[0-4])$/.test(code)) return code;
  if (/^Numpad([0-9]|Add|Subtract|Multiply|Divide|Decimal)$/.test(code)) return code;
  if (["Space", "PageUp", "PageDown", "Home", "End", "Insert", "Delete", "Pause"].includes(code)) return code;
  return arrows[code] ?? "";
}

/** A field that records the next key combination pressed in it. */
function HotkeyInput(props: { label: string; value: string; error?: string; onChange: (v: string) => void }) {
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Tab") return; // keep keyboard navigation working
    e.preventDefault();
    if (e.key === "Backspace" || e.key === "Escape") return props.onChange("");
    const key = keyName(e.code);
    if (!key) return; // a modifier on its own, or a key that can't be bound
    const mods = [e.ctrlKey && "Ctrl", e.altKey && "Alt", e.shiftKey && "Shift", e.metaKey && "Win"].filter(Boolean);
    props.onChange([...mods, key].join("+"));
  };
  return (
    <label className="field">
      {props.label}
      <input type="text" readOnly value={props.value} placeholder="Click, then press keys" onKeyDown={onKeyDown} />
      {props.error && <span className="bad-text">{props.error}</span>}
    </label>
  );
}

export function SettingsTab({ state, config, setConfig, run, update, setUpdate }: TabProps) {
  const [draft, setDraft] = useState(config);
  const setMcp = (mcp: { enabled: boolean; allowLimits: boolean }) =>
    run(async () => setConfig(await api<Config>("POST", "/api/mcp", mcp)));
  const [diag, setDiag] = useState("");
  const [diagCopied, setDiagCopied] = useState(false);
  const loadDiag = () => run(async () => setDiag(await fetchDiagnostics()));
  const copyDiag = () =>
    run(async () => {
      const text = await fetchDiagnostics();
      setDiag(text);
      await navigator.clipboard.writeText(text);
      setDiagCopied(true);
      setTimeout(() => setDiagCopied(false), 1500);
    });
  useEffect(() => setDraft(config), [config]);
  const [autostart, setAutostart] = useState<{ supported: boolean; enabled: boolean } | null>(null);
  useEffect(() => {
    api<{ supported: boolean; enabled: boolean }>("GET", "/api/autostart").then(setAutostart, () => {});
  }, []);
  const profile = (p: Partial<Profile>) => setDraft({ ...draft, profile: { ...draft.profile, ...p } });
  const [hotkeys, setHotkeys] = useState<{ supported: boolean; commands: string[]; errors: Record<string, string> } | null>(null);
  // Re-read after every save: that is when the keys are registered.
  useEffect(() => {
    api<typeof hotkeys>("GET", "/api/hotkeys").then(setHotkeys, () => {});
  }, [config.hotkeys]);
  const fileInput = useRef<HTMLInputElement>(null);
  const restore = (file: File) =>
    run(async () => {
      let backup: unknown;
      try {
        backup = JSON.parse(await file.text());
      } catch {
        throw new Error("That file is not a Stream Treadmill backup");
      }
      setConfig(await api<Config>("POST", "/api/restore", backup));
    });
  const dirty = JSON.stringify(draft) !== JSON.stringify(config);
  const u = draft.units;
  const limit = (p: Partial<Limits>) => setDraft({ ...draft, limits: { ...draft.limits, ...p } });
  // Actions and the overlay are edited on their own tabs; never overwrite them from here.
  const save = () =>
    run(async () =>
      setConfig(await api<Config>("PUT", "/api/config", { ...draft, actions: config.actions, overlay: config.overlay })),
    );

  return (
    <>
      <Card title="Safety limits">
        <p className="hint">
          Nothing the app sends to the treadmill, from viewers or from you, goes outside these limits. Viewers can never
          start a stopped belt.
        </p>
        <div className="row">
          <label className="field">
            Min speed ({speedUnit(u)})
            <Num step={0.1} min={0} value={toUserSpeed(draft.limits.minSpeedKmh, u)} onChange={(v) => limit({ minSpeedKmh: fromUserSpeed(v, u) })} />
          </label>
          <label className="field">
            Max speed ({speedUnit(u)})
            <Num step={0.1} min={0} value={toUserSpeed(draft.limits.maxSpeedKmh, u)} onChange={(v) => limit({ maxSpeedKmh: fromUserSpeed(v, u) })} />
          </label>
          <label className="field">
            Min incline (%)
            <Num step={0.5} value={draft.limits.minInclinePct} onChange={(v) => limit({ minInclinePct: v })} />
          </label>
          <label className="field">
            Max incline (%)
            <Num step={0.5} value={draft.limits.maxInclinePct} onChange={(v) => limit({ maxInclinePct: v })} />
          </label>
          <label className="field">
            Gap between viewer actions (s)
            <Num min={0} value={draft.limits.cooldownSec} onChange={(v) => limit({ cooldownSec: Math.round(v) })} />
          </label>
          <label className="field">
            Heart rate limit (bpm, 0 = off)
            <Num min={0} value={draft.limits.heartRateLimit} onChange={(v) => limit({ heartRateLimit: Math.round(v) })} />
          </label>
        </div>
        <p className="hint">
          With a heart rate limit, once your heart rate has been at or above it for five seconds, rewards that raise
          the speed or incline are hidden and refused, and timed ones already running are undone early. They come
          back when it has stayed five beats under the limit for twenty seconds. Your own controls are never blocked.
        </p>
      </Card>

      <Card title="About you">
        <div className="row">
          <label className="field">
            Weight ({weightUnit(u)})
            <Num
              min={0}
              value={Math.round(toUserWeight(draft.profile.weightKg, u) * 10) / 10}
              onChange={(v) => profile({ weightKg: fromUserWeight(v, u) })}
            />
          </label>
          <label className="field">
            Maximum heart rate (bpm)
            <Num min={0} value={draft.profile.maxHeartRate} onChange={(v) => profile({ maxHeartRate: Math.round(v) })} />
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={draft.profile.estimateCalories}
              onChange={(e) => profile({ estimateCalories: e.target.checked })}
            />
            Always estimate calories, even if the treadmill counts them
          </label>
        </div>
        <p className="hint">
          Calories come from the treadmill when it reports them; otherwise they are estimated from speed, incline and
          your weight. Maximum heart rate sets the five heart rate zones (a common rule of thumb is 220 minus your
          age). Both stay on this PC.
        </p>
      </Card>

      <Card title="Units">
        <div className="row">
          {(["imperial", "metric"] as Units[]).map((x) => (
            <label key={x} className="check">
              <input type="radio" name="units" checked={u === x} onChange={() => setDraft({ ...draft, units: x })} />
              {x === "imperial" ? "Miles (mph, mi)" : "Kilometres (km/h, km)"}
            </label>
          ))}
        </div>
      </Card>

      <Card title="Windows">
        <div className="row">
          <label className="check">
            <input
              type="checkbox"
              disabled={!autostart?.supported}
              checked={autostart?.enabled ?? false}
              onChange={(e) =>
                run(async () => setAutostart(await api("POST", "/api/autostart", { enabled: e.target.checked })))
              }
            />
            Start Stream Treadmill when I sign in to Windows
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={draft.closeToTray}
              onChange={(e) => setDraft({ ...draft, closeToTray: e.target.checked })}
            />
            Keep running in the notification area when I close the window
          </label>
        </div>
        <div className="row">
          <label className="check">
            <input type="checkbox" checked={draft.appSound} onChange={(e) => setDraft({ ...draft, appSound: e.target.checked })} />
            Play a sound in this app when a viewer action lands
          </label>
        </div>
        <p className="hint">
          The sound is for you on the treadmill: it rises when things get harder and falls when they get easier. It
          uses the sound and volume chosen on the Overlay tab (the chime if that is set to none), or the action’s own
          sound if it has one, and plays even while the window is hidden.
        </p>
        <p className="hint">
          With the second option on, closing the window hides it; the overlay and viewer rewards keep working. Click
          the treadmill icon near the clock to bring the window back, or right-click it and choose Quit to exit.
          {autostart && !autostart.supported && " Starting with the system is only available in the Windows app."}
        </p>
      </Card>

      <Card title="Keyboard shortcuts">
        <p className="hint">
          These work whichever window has the focus, including a game. Click a box and press the combination;
          Backspace clears it. Letters and digits need Ctrl, Alt or Win; function and number-pad keys can stand
          alone. Speed steps are 0.1 {speedUnit(u)}, incline steps 0.5 %, and everything stays inside the safety
          limits.
          {hotkeys && !hotkeys.supported && " Shortcuts only take effect in the Windows app."}
        </p>
        <div className="hotkeys">
          {(hotkeys?.commands ?? Object.keys(hotkeyLabels)).map((cmd) => (
            <HotkeyInput
              key={cmd}
              label={hotkeyLabels[cmd] ?? cmd}
              value={draft.hotkeys[cmd] ?? ""}
              error={draft.hotkeys[cmd] === config.hotkeys[cmd] ? hotkeys?.errors[cmd] : undefined}
              onChange={(v) => {
                const next = { ...draft.hotkeys, [cmd]: v };
                if (!v) delete next[cmd];
                setDraft({ ...draft, hotkeys: next });
              }}
            />
          ))}
        </div>
      </Card>

      <Card title="AI assistant access">
        <div className="row">
          <label className="check">
            <input
              type="checkbox"
              checked={config.mcp.enabled}
              onChange={(e) => setMcp({ enabled: e.target.checked, allowLimits: e.target.checked && config.mcp.allowLimits })}
            />
            Let an AI assistant on this PC read and change the settings
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={config.mcp.allowLimits}
              disabled={!config.mcp.enabled}
              onChange={(e) => setMcp({ enabled: true, allowLimits: e.target.checked })}
            />
            Also let it change the safety limits
          </label>
        </div>
        {config.mcp.enabled && (
          <div className="row">
            <label className="field grow">
              MCP server address
              <input type="text" readOnly value={config.mcp.url} onFocus={(e) => e.target.select()} />
            </label>
            <button onClick={() => navigator.clipboard?.writeText(config.mcp.url)}>Copy</button>
            <button onClick={() => openExternal(config.mcp.guideUrl)}>Read the guide</button>
          </div>
        )}
        <p className="hint">
          Off unless you turn it on. This is an MCP server for assistants such as Claude: add the address above as an
          HTTP MCP server, for example <code>claude mcp add --transport http stream-treadmill {config.mcp.url}</code>.
          The assistant can read the live readings and change settings (overlay, actions, programs, chat, shortcuts);
          it has no way to start, stop or change the belt, to switch viewer control, or to see your sign-ins. Its
          changes take effect at once and appear in the Activity list on the Dashboard as “assistant”. The guide
          it reads, with the safety systems, is at <code>{config.mcp.guideUrl}</code>. Only programs on this PC can
          reach it.
        </p>
      </Card>

      <Card title="Test mode">
        <div className="row">
          <label className="check">
            <input
              type="checkbox"
              checked={state.testMode}
              onChange={(e) => run(() => api("POST", "/api/test-mode", { enabled: e.target.checked }))}
            />
            Test mode: do not count what I walk
          </label>
        </div>
        <p className="hint">
          For trying actions, programs and the overlay on the real treadmill. While it is on, what you walk is not
          added to the lifetime distance, sets no records, does not count for streaks or the History charts, and
          is not uploaded to Strava by itself. Everything else works as usual, and the sessions still appear in
          the History list, marked “test”. Turning it on or off ends the current session and starts a new one. It
          stays on until you turn it off, also after a restart.
        </p>
      </Card>

      <Card title="Backup">
        <p className="hint">
          A backup is one file with your settings, actions, programs, overlay style, remembered devices, lifetime
          distance and session history. It holds no sign-in tokens or secrets, so after restoring on another PC you
          connect Twitch and Kick again. Restoring replaces the current settings and adds the backup’s sessions to
          the history.
        </p>
        <div className="row">
          <button onClick={() => run(async () => openExternal(await apiUrl("/api/backup")))}>Save a backup</button>
          <button onClick={() => fileInput.current?.click()}>Restore from a backup…</button>
          <input
            ref={fileInput}
            type="file"
            accept=".json,application/json"
            hidden
            onChange={(e) => {
              const file = e.target.files?.[0];
              e.target.value = "";
              if (file && window.confirm("Replace the current settings with the ones in this backup?")) restore(file);
            }}
          />
        </div>
      </Card>

      <Card title="Lifetime distance">
        <p className="status">
          Total walked: {toUserDistance(state.totalDistanceM, config.units).toFixed(2)} {distanceUnit(config.units)}
        </p>
        <p className="hint">
          Adds up across sessions on real treadmills (the simulator doesn’t count). “Reset session” on the Dashboard
          only clears the current session.
        </p>
        <div className="row">
          <button
            className="danger"
            onClick={() => {
              if (window.confirm("Reset the lifetime distance to zero? This cannot be undone.")) {
                run(() => api("POST", "/api/total/reset"));
              }
            }}
          >
            Reset lifetime distance
          </button>
        </div>
      </Card>

      <Card title="Updates">
        <p className="status">
          Installed version: {update?.current ?? "unknown"}.{" "}
          {update?.state === "checking" && "Checking…"}
          {update?.state === "idle" && update.checked.startsWith("0001") && "Not checked yet."}
          {update?.state === "idle" && !update.checked.startsWith("0001") &&
            (update.available ? `Version ${update.latest} is available.` : "You have the latest version.")}
        </p>
        {update?.error && <p className="bad-text">{update.error}</p>}
        {update && !update.canInstall && (
          <p className="hint">This build can’t update itself; new versions come from the releases page.</p>
        )}
        <div className="row">
          <button onClick={() => run(async () => setUpdate(await api<UpdateStatus>("POST", "/api/update/check")))}>
            Check for updates
          </button>
        </div>
        <p className="hint">
          The app checks GitHub when it starts and every six hours. It never installs anything until you press
          “Install and restart”, and it only accepts a download that matches the checksum GitHub publishes for the
          release.
        </p>
      </Card>

      <Card title="Diagnostics">
        <p className="hint">
          A record of what the app did with Bluetooth, Twitch and Kick, for troubleshooting. It contains Bluetooth
          device names and addresses and your channel names, but no passwords, tokens or sign-in codes. It is also
          saved as <code>diagnostics.log</code> next to the settings file.
        </p>
        <div className="row">
          <button className="primary" onClick={copyDiag}>
            {diagCopied ? "Copied" : "Copy diagnostics"}
          </button>
          <button onClick={loadDiag}>{diag ? "Refresh" : "Show"}</button>
        </div>
        {diag && <textarea className="diag" readOnly value={diag} onFocus={(e) => e.target.select()} />}
      </Card>

      <div className="row sticky">
        <span className="grow" />
        {dirty && <span className="muted">Unsaved changes</span>}
        <button disabled={!dirty} onClick={() => setDraft(config)}>
          Discard
        </button>
        <button className="primary" disabled={!dirty} onClick={save}>
          Save settings
        </button>
      </div>
    </>
  );
}
