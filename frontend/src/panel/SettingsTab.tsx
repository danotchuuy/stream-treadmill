import { useEffect, useState } from "react";
import {
  api,
  fetchDiagnostics,
  UpdateStatus,
  Config,
  distanceUnit,
  fromUserSpeed,
  Limits,
  speedUnit,
  toUserDistance,
  toUserSpeed,
  Units,
} from "../api";
import { Card, Num, TabProps } from "./shared";

export function SettingsTab({ state, config, setConfig, run, update, setUpdate }: TabProps) {
  const [draft, setDraft] = useState(config);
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
        </div>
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

      <Card title="Lifetime distance">
        <p className="status">
          Total walked: {toUserDistance(state.totalDistanceM, config.units).toFixed(2)} {distanceUnit(config.units)}
        </p>
        <p className="hint">
          Adds up across sessions on real treadmills (the simulator doesn’t count). “Reset distance and time” on the
          Dashboard only clears the current session.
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
