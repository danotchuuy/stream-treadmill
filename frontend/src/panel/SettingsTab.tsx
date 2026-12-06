import { useEffect, useState } from "react";
import { api, Config, fromUserSpeed, Limits, OverlayOptions, speedUnit, toUserSpeed, Units } from "../api";
import { Card, Num, TabProps } from "./shared";

export function SettingsTab({ config, setConfig, run }: TabProps) {
  const [draft, setDraft] = useState(config);
  const [copied, setCopied] = useState(false);
  useEffect(() => setDraft(config), [config]);
  const dirty = JSON.stringify(draft) !== JSON.stringify(config);
  const u = draft.units;
  const limit = (p: Partial<Limits>) => setDraft({ ...draft, limits: { ...draft.limits, ...p } });
  const overlay = (p: Partial<OverlayOptions>) => setDraft({ ...draft, overlay: { ...draft.overlay, ...p } });
  // Actions are edited on their own tab; never overwrite them from here.
  const save = () =>
    run(async () => setConfig(await api<Config>("PUT", "/api/config", { ...draft, actions: config.actions })));

  const overlayToggles: [keyof OverlayOptions, string][] = [
    ["showSpeed", "Speed"],
    ["showDistance", "Distance"],
    ["showIncline", "Incline"],
    ["showHeartRate", "Heart rate"],
  ];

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

      <Card title="OBS overlay">
        <p className="hint">
          In OBS, add a Browser source with this URL (suggested size 840 × 120). Add <code>?layout=column</code> to stack
          the stats vertically. Stream Treadmill must be running for the overlay to update.
        </p>
        <div className="row">
          <input type="text" readOnly className="grow" value={config.overlayUrl} onFocus={(e) => e.target.select()} />
          <button
            onClick={() =>
              navigator.clipboard.writeText(config.overlayUrl).then(() => {
                setCopied(true);
                setTimeout(() => setCopied(false), 1500);
              })
            }
          >
            {copied ? "Copied" : "Copy URL"}
          </button>
        </div>
        <div className="row">
          {overlayToggles.map(([key, label]) => (
            <label key={key} className="check">
              <input type="checkbox" checked={draft.overlay[key]} onChange={(e) => overlay({ [key]: e.target.checked })} />
              {label}
            </label>
          ))}
        </div>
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
