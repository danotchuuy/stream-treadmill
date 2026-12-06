import { CSSProperties } from "react";
import {
  distanceUnit,
  formatDuration,
  LiveState,
  OverlayOptions,
  speedUnit,
  toUserDistance,
  toUserSpeed,
} from "../api";
import "./overlay.css";

function Stat({ label, value, unit }: { label: string; value: string; unit: string }) {
  return (
    <div className="stat">
      <div className="label">{label}</div>
      <div className="value">
        {value}
        {unit && <span className="unit">{unit}</span>}
      </div>
    </div>
  );
}

function rgba(hex: string, alpha: number): string {
  const n = parseInt(hex.slice(1), 16);
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${alpha})`;
}

/** The overlay itself. Used by the OBS page and by the editor's preview. */
export function OverlayView({ state, options: o }: { state: LiveState; options: OverlayOptions }) {
  const u = state.units;
  // Sizes in overlay.css are in em, so the scale is just the root font size.
  const style = {
    fontSize: `${16 * o.scale}px`,
    fontFamily: `${JSON.stringify(o.fontFamily)}, "Segoe UI", system-ui, sans-serif`,
    gap: `${o.gap * o.scale}px`,
    "--ov-text": o.textColor,
    "--ov-label": o.labelColor,
    "--ov-bg": rgba(o.backgroundColor, o.backgroundOpacity),
    "--ov-radius": `${o.cornerRadius * o.scale}px`,
  } as CSSProperties;
  return (
    <>
      {o.customCss && <style>{o.customCss}</style>}
      <div className={`overlay ${o.layout} ${o.showLabels ? "" : "no-labels"}`} style={style}>
        {o.showSpeed && <Stat label="Speed" value={toUserSpeed(state.speedKmh, u).toFixed(1)} unit={speedUnit(u)} />}
        {o.showDistance && (
          <Stat label="Distance" value={toUserDistance(state.distanceM, u).toFixed(2)} unit={distanceUnit(u)} />
        )}
        {o.showIncline && <Stat label="Incline" value={state.inclinePct.toFixed(1)} unit="%" />}
        {o.showHeartRate && (
          <Stat label="Heart rate" value={state.heartRate > 0 ? String(state.heartRate) : "–"} unit="bpm" />
        )}
        {o.showTime && <Stat label="Time" value={formatDuration(state.movingSec)} unit="" />}
        {o.showTotal && (
          <Stat label="Total" value={toUserDistance(state.totalDistanceM, u).toFixed(1)} unit={distanceUnit(u)} />
        )}
      </div>
    </>
  );
}
