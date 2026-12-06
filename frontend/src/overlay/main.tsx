import { createRoot } from "react-dom/client";
import { distanceUnit, speedUnit, toUserDistance, toUserSpeed, useLiveState } from "../api";
import "./overlay.css";

function Stat({ label, value, unit }: { label: string; value: string; unit: string }) {
  return (
    <div className="stat">
      <div className="label">{label}</div>
      <div className="value">
        {value}
        <span className="unit">{unit}</span>
      </div>
    </div>
  );
}

function Overlay() {
  const { state } = useLiveState();
  if (!state) return null;
  const { units: u, overlay: o } = state;
  // ?layout=column stacks the stats vertically.
  const layout = new URLSearchParams(location.search).get("layout") === "column" ? "column" : "row";
  return (
    <div className={`overlay ${layout}`}>
      {o.showSpeed && <Stat label="Speed" value={toUserSpeed(state.speedKmh, u).toFixed(1)} unit={speedUnit(u)} />}
      {o.showDistance && (
        <Stat label="Distance" value={toUserDistance(state.distanceM, u).toFixed(2)} unit={distanceUnit(u)} />
      )}
      {o.showIncline && <Stat label="Incline" value={state.inclinePct.toFixed(1)} unit="%" />}
      {o.showHeartRate && (
        <Stat label="Heart rate" value={state.heartRate > 0 ? String(state.heartRate) : "–"} unit="bpm" />
      )}
    </div>
  );
}

createRoot(document.getElementById("root")!).render(<Overlay />);
