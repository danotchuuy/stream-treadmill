import { useEffect, useState } from "react";
import { AlertSound, api, Config, distanceUnit, fromUserDistance, OverlayOptions, toUserDistance } from "../api";
import { OverlayView } from "../overlay/OverlayView";
import { alertSounds, playAlert } from "../sound";
import { Card, Num, TabProps } from "./shared";

/** Must match DefaultOverlay in internal/config/config.go, toggles aside. */
const defaultStyle = {
  layout: "row",
  fontFamily: "Segoe UI",
  scale: 1,
  textColor: "#ffffff",
  labelColor: "#a9b4c7",
  backgroundColor: "#0e1016",
  backgroundOpacity: 0.78,
  cornerRadius: 14,
  gap: 12,
  showLabels: true,
  customCss: "",
} satisfies Partial<OverlayOptions>;

const fonts = ["Segoe UI", "Arial", "Bahnschrift", "Consolas", "Georgia", "Impact", "Tahoma", "Trebuchet MS", "Verdana"];

const toggles: [keyof OverlayOptions, string][] = [
  ["showSpeed", "Speed"],
  ["showPace", "Pace"],
  ["showDistance", "Session distance"],
  ["showIncline", "Incline"],
  ["showElevation", "Climb"],
  ["showHeartRate", "Heart rate"],
  ["showCalories", "Calories"],
  ["showTime", "Moving time"],
  ["showTotal", "Total distance"],
];

function Slider(props: { label: string; value: number; min: number; max: number; step: number; show: string; onChange: (v: number) => void }) {
  return (
    <label className="field slider">
      <span>
        {props.label} <strong>{props.show}</strong>
      </span>
      <input
        type="range"
        min={props.min}
        max={props.max}
        step={props.step}
        value={props.value}
        onChange={(e) => props.onChange(parseFloat(e.target.value))}
      />
    </label>
  );
}

function Color(props: { label: string; value: string; onChange: (v: string) => void }) {
  return (
    <label className="field">
      {props.label}
      <input type="color" value={props.value} onChange={(e) => props.onChange(e.target.value)} />
    </label>
  );
}

export function OverlayTab({ state, config, setConfig, run }: TabProps) {
  const [draft, setDraft] = useState(config.overlay);
  const [copied, setCopied] = useState(false);
  const [dark, setDark] = useState(true);
  useEffect(() => setDraft(config.overlay), [config.overlay]);
  const dirty = JSON.stringify(draft) !== JSON.stringify(config.overlay);
  const set = (p: Partial<OverlayOptions>) => setDraft({ ...draft, ...p });
  const save = () => run(async () => setConfig(await api<Config>("PUT", "/api/config", { ...config, overlay: draft })));
  const customFont = !fonts.includes(draft.fontFamily);

  return (
    <>
      <Card
        title="Preview"
        aside={
          <label className="check">
            <input type="checkbox" checked={dark} onChange={(e) => setDark(e.target.checked)} />
            Dark backdrop
          </label>
        }
      >
        <div className={dark ? "preview dark" : "preview"}>
          <OverlayView state={state} options={draft} />
        </div>
        {state.overlayHidden && (
          <p className="warn-text">
            The overlay is hidden on your stream right now.{" "}
            <button onClick={() => run(() => api("POST", "/api/overlay/hidden", { hidden: false }))}>Show it</button>
          </p>
        )}
        <p className="hint">
          Live data, your unsaved changes. The backdrop stands in for your stream; the real overlay is transparent.
          OBS updates as soon as you save.
        </p>
      </Card>

      <Card title="What to show">
        <div className="row">
          {toggles.map(([key, label]) => (
            <label key={key} className="check">
              <input type="checkbox" checked={draft[key] as boolean} onChange={(e) => set({ [key]: e.target.checked })} />
              {label}
            </label>
          ))}
        </div>
        <div className="row">
          <label className="check">
            <input type="checkbox" checked={draft.showLabels} onChange={(e) => set({ showLabels: e.target.checked })} />
            Show the captions (“Speed”, “Incline”…)
          </label>
          <label className="check">
            <input type="checkbox" checked={draft.heartRateZones} onChange={(e) => set({ heartRateZones: e.target.checked })} />
            Colour the heart rate by zone
          </label>
        </div>
        <div className="row">
          <label className="check">
            <input type="checkbox" checked={draft.showAlerts} onChange={(e) => set({ showAlerts: e.target.checked })} />
            Announce viewer actions (who, what, and a countdown for timed ones)
          </label>
          <label className="field">
            Alert sound
            <select value={draft.alertSound} onChange={(e) => set({ alertSound: e.target.value as AlertSound })}>
              {alertSounds.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.label}
                </option>
              ))}
            </select>
          </label>
          <Slider label="Volume" min={0} max={1} step={0.05} value={draft.alertVolume} show={`${Math.round(draft.alertVolume * 100)}%`} onChange={(v) => set({ alertVolume: v })} />
          <button disabled={draft.alertSound === "off"} onClick={() => run(() => playAlert(draft.alertSound, draft.alertVolume, true))}>
            Play “harder”
          </button>
          <button disabled={draft.alertSound === "off"} onClick={() => run(() => playAlert(draft.alertSound, draft.alertVolume, false))}>
            Play “easier”
          </button>
        </div>
        <div className="row">
          <label className="check">
            <input type="checkbox" checked={draft.showProgram} onChange={(e) => set({ showProgram: e.target.checked })} />
            Show the running program and its countdown
          </label>
          <label className="check">
            <input type="checkbox" checked={draft.showLeaderboard} onChange={(e) => set({ showLeaderboard: e.target.checked })} />
            Show the top viewers (most actions this session)
          </label>
        </div>
        <p className="hint">
          Heart rate zones come from your maximum heart rate in Settings. To see an alert here, press “Test now” on
          an action with the simulator connected. The alert sound plays in OBS through the browser source (tick
          “Control audio via OBS” on the source to mix or monitor it); the preview here stays silent. Settings has
          a separate option to play it in this app for you. An action can have its own sound instead, including a
          sound file of yours; choose it on the Actions tab.
        </p>
      </Card>

      <Card title="Distance goal">
        <div className="row">
          <label className="check">
            <input type="checkbox" checked={draft.showGoal} onChange={(e) => set({ showGoal: e.target.checked })} />
            Show a progress bar
          </label>
          <label className="field">
            Goal ({distanceUnit(state.units)}, 0 = none)
            <Num
              step={0.5}
              min={0}
              value={toUserDistance(draft.goalDistanceM, state.units)}
              onChange={(v) => set({ goalDistanceM: Math.max(0, fromUserDistance(v, state.units)) })}
            />
          </label>
          <label className="field grow">
            Caption
            <input type="text" maxLength={40} value={draft.goalLabel} onChange={(e) => set({ goalLabel: e.target.value })} />
          </label>
        </div>
        <p className="hint">
          Counts this session’s distance, so press “Reset session” on the Dashboard when a stream starts.
        </p>
      </Card>

      <Card
        title="Style"
        aside={<button onClick={() => set(defaultStyle)}>Reset style to defaults</button>}
      >
        <div className="row">
          {(["row", "column"] as const).map((l) => (
            <label key={l} className="check">
              <input type="radio" name="layout" checked={draft.layout === l} onChange={() => set({ layout: l })} />
              {l === "row" ? "Side by side" : "Stacked"}
            </label>
          ))}
          <label className="field">
            Font
            <select
              value={customFont ? "" : draft.fontFamily}
              onChange={(e) => set({ fontFamily: e.target.value || "My font" })}
            >
              {fonts.map((f) => (
                <option key={f} value={f}>
                  {f}
                </option>
              ))}
              <option value="">Other…</option>
            </select>
          </label>
          {customFont && (
            <label className="field">
              Font name (must be installed on this PC)
              <input type="text" value={draft.fontFamily} maxLength={100} onChange={(e) => set({ fontFamily: e.target.value })} />
            </label>
          )}
        </div>
        <div className="row">
          <Color label="Numbers" value={draft.textColor} onChange={(v) => set({ textColor: v })} />
          <Color label="Captions and units" value={draft.labelColor} onChange={(v) => set({ labelColor: v })} />
          <Color label="Background" value={draft.backgroundColor} onChange={(v) => set({ backgroundColor: v })} />
        </div>
        <div className="row">
          <Slider label="Size" min={0.5} max={3} step={0.05} value={draft.scale} show={`${Math.round(draft.scale * 100)}%`} onChange={(v) => set({ scale: v })} />
          <Slider label="Background opacity" min={0} max={1} step={0.01} value={draft.backgroundOpacity} show={`${Math.round(draft.backgroundOpacity * 100)}%`} onChange={(v) => set({ backgroundOpacity: v })} />
          <Slider label="Rounded corners" min={0} max={60} step={1} value={draft.cornerRadius} show={`${draft.cornerRadius}`} onChange={(v) => set({ cornerRadius: v })} />
          <Slider label="Spacing" min={0} max={60} step={1} value={draft.gap} show={`${draft.gap}`} onChange={(v) => set({ gap: v })} />
        </div>
      </Card>

      <Card title="Custom CSS (optional)">
        <p className="hint">
          For anything the controls don’t cover. The elements are <code>.overlay</code>, <code>.stat</code>,{" "}
          <code>.label</code>, <code>.value</code>, <code>.unit</code>, <code>.goal</code> and <code>.alert</code>; each
          tile also has its own class, such as <code>.stat-speed</code>. Example:{" "}
          <code>{".overlay .value { text-shadow: 0 2px 6px #000; }"}</code>
        </p>
        <textarea
          className="diag css"
          spellCheck={false}
          value={draft.customCss}
          maxLength={20000}
          onChange={(e) => set({ customCss: e.target.value })}
        />
      </Card>

      <Card title="Add it to OBS">
        <p className="hint">
          Add a Browser source with this URL and make it large enough for the preview above. Adding{" "}
          <code>?layout=column</code> or <code>?layout=row</code> to the URL overrides the layout for that one source.
          Stream Treadmill must be running for the overlay to update.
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
      </Card>

      <div className="row sticky">
        <span className="grow" />
        {dirty && <span className="muted">Unsaved changes</span>}
        <button disabled={!dirty} onClick={() => setDraft(config.overlay)}>
          Discard
        </button>
        <button className="primary" disabled={!dirty} onClick={save}>
          Save overlay
        </button>
      </div>
    </>
  );
}
