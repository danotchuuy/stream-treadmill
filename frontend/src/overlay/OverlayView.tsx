import { CSSProperties } from "react";
import {
  Alert,
  distanceUnit,
  elevationUnit,
  formatChange,
  formatDuration,
  formatPace,
  LiveState,
  OverlayOptions,
  speedUnit,
  toUserDistance,
  toUserElevation,
  toUserSpeed,
  useNow,
} from "../api";
import { useAlertSound } from "../sound";
import "./overlay.css";

function Stat(props: { id: string; label: string; value: string; unit: string; className?: string }) {
  return (
    <div className={`stat stat-${props.id} ${props.className ?? ""}`}>
      <div className="label">{props.label}</div>
      <div className="value">
        {props.value}
        {props.unit && <span className="unit">{props.unit}</span>}
      </div>
    </div>
  );
}

function rgba(hex: string, alpha: number): string {
  const n = parseInt(hex.slice(1), 16);
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${alpha})`;
}

/** How long an alert for a lasting (untimed) change stays up. */
const ALERT_MS = 8000;
const alertEnd = (a: Alert) => a.endsMs || a.atMs + ALERT_MS;

function AlertBox({ alert: a, now, state }: { alert: Alert; now: number; state: LiveState }) {
  if (a.kind) {
    return (
      <div className={`alert alert-${a.kind}`}>
        <div className="alert-text">{a.text}</div>
      </div>
    );
  }
  const left = Math.max(0, alertEnd(a) - now);
  const who = a.platform === "test" ? "Test" : a.user;
  return (
    <div className="alert">
      <div className="alert-who">
        <strong>{who}</strong> {a.action}
      </div>
      <div className="alert-what">
        {formatChange(a.applied, a.incline, state.units)}
        {a.endsMs > 0 && <span className="alert-time">{formatDuration(Math.ceil(left / 1000))}</span>}
      </div>
      {a.endsMs > 0 && (
        <div className="bar">
          <div className="bar-fill" style={{ width: `${Math.min(100, (left / (a.durationSec * 1000)) * 100)}%` }} />
        </div>
      )}
    </div>
  );
}

function ProgramBox({ state }: { state: LiveState }) {
  const p = state.program!;
  const u = state.units;
  const target = (speed: number, incline: number) =>
    `${toUserSpeed(speed, u).toFixed(1)} ${speedUnit(u)}${p.setIncline ? ` · ${incline.toFixed(1)} %` : ""}`;
  return (
    <div className="program">
      <div className="goal-text">
        <span className="label">
          {p.name} · {p.step}/{p.steps}
          {p.rounds !== 1 && ` · round ${p.round}${p.rounds > 0 ? `/${p.rounds}` : ""}`}
        </span>
        <span className="goal-value">{p.waiting ? "paused" : formatDuration(Math.ceil(p.remainingSec))}</span>
      </div>
      <div className="program-now">{target(p.speedKmh, p.inclinePct)}</div>
      <div className="program-next">
        {p.hasNext
          ? `Next: ${target(p.nextSpeedKmh, p.nextInclinePct)}`
          : p.cooldown && p.stopAtEnd
            ? "Then the belt stops"
            : "Last step"}
      </div>
    </div>
  );
}

/**
 * The overlay itself. Used by the OBS page and by the editor's preview;
 * only the OBS page passes `sound`, so the editor stays quiet. `hidden`
 * fades everything out but leaves the sounds playing.
 */
export function OverlayView(props: { state: LiveState; options: OverlayOptions; sound?: boolean; hidden?: boolean }) {
  const { state, options: o } = props;
  useAlertSound(state.alerts, !!props.sound, o.showAlerts ? o.alertSound : "off", o.alertVolume);
  const u = state.units;
  const shown = o.showAlerts ? state.alerts : [];
  const now = useNow(shown.some((a) => Date.now() < alertEnd(a)));
  const alerts = shown.filter((a) => now < alertEnd(a)).slice(-3);
  const goal = o.showGoal && o.goalDistanceM > 0;
  const progress = goal ? Math.min(1, state.distanceM / o.goalDistanceM) : 0;

  // Sizes in overlay.css are in em, so the scale is just the root font size.
  const style = {
    fontSize: `${16 * o.scale}px`,
    fontFamily: `${JSON.stringify(o.fontFamily)}, "Segoe UI", system-ui, sans-serif`,
    "--ov-text": o.textColor,
    "--ov-label": o.labelColor,
    "--ov-bg": rgba(o.backgroundColor, o.backgroundOpacity),
    "--ov-radius": `${o.cornerRadius * o.scale}px`,
    "--ov-gap": `${o.gap * o.scale}px`,
  } as CSSProperties;
  const zone = o.heartRateZones && state.hrZone > 0 ? `zone-${state.hrZone}` : "";
  return (
    <>
      {o.customCss && <style>{o.customCss}</style>}
      <div className={props.hidden ? "overlay-root overlay-hidden" : "overlay-root"} style={style}>
        <div className={`overlay ${o.layout} ${o.showLabels ? "" : "no-labels"}`}>
          {o.showSpeed && (
            <Stat id="speed" label="Speed" value={toUserSpeed(state.speedKmh, u).toFixed(1)} unit={speedUnit(u)} />
          )}
          {o.showPace && <Stat id="pace" label="Pace" value={formatPace(state.speedKmh, u)} unit={`/${distanceUnit(u)}`} />}
          {o.showDistance && (
            <Stat id="distance" label="Distance" value={toUserDistance(state.distanceM, u).toFixed(2)} unit={distanceUnit(u)} />
          )}
          {o.showIncline && <Stat id="incline" label="Incline" value={state.inclinePct.toFixed(1)} unit="%" />}
          {o.showElevation && (
            <Stat id="climb" label="Climb" value={toUserElevation(state.elevationM, u).toFixed(0)} unit={elevationUnit(u)} />
          )}
          {o.showHeartRate && (
            <Stat
              id="heart"
              className={zone}
              label="Heart rate"
              value={state.heartRate > 0 ? String(state.heartRate) : "–"}
              unit="bpm"
            />
          )}
          {o.showCalories && <Stat id="calories" label="Calories" value={Math.round(state.caloriesKcal).toString()} unit="kcal" />}
          {o.showTime && <Stat id="time" label="Time" value={formatDuration(state.movingSec)} unit="" />}
          {o.showTotal && (
            <Stat id="total" label="Total" value={toUserDistance(state.totalDistanceM, u).toFixed(1)} unit={distanceUnit(u)} />
          )}
        </div>
        {goal && (
          <div className={progress >= 1 ? "goal done" : "goal"}>
            <div className="goal-text">
              <span className="label">{progress >= 1 ? `${o.goalLabel || "Goal"} reached!` : o.goalLabel || "Goal"}</span>
              <span className="goal-value">
                {toUserDistance(state.distanceM, u).toFixed(2)} / {toUserDistance(o.goalDistanceM, u).toFixed(2)}
                <span className="unit">{distanceUnit(u)}</span>
              </span>
            </div>
            <div className="bar">
              <div className="bar-fill" style={{ width: `${progress * 100}%` }} />
            </div>
          </div>
        )}
        {o.showProgram && state.program && <ProgramBox state={state} />}
        {o.showLeaderboard && state.leaders.length > 0 && (
          <div className="leaders">
            <div className="label">Top viewers</div>
            <ol>
              {state.leaders.map((l) => (
                <li key={l.user}>
                  <span className="leader-name">{l.user}</span>
                  <span className="leader-count">{l.count}</span>
                </li>
              ))}
            </ol>
          </div>
        )}
        {state.countdown > 0 && (
          <div className="countdown" key={state.countdown}>
            <div className="label">Starting in</div>
            <div className="countdown-number">{state.countdown}</div>
          </div>
        )}
        {alerts.length > 0 && (
          <div className="alerts">
            {alerts.map((a) => (
              <AlertBox key={a.id} alert={a} now={now} state={state} />
            ))}
          </div>
        )}
      </div>
    </>
  );
}
