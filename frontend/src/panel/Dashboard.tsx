import {
  api,
  distanceUnit,
  elevationUnit,
  formatDuration,
  formatPace,
  fromUserSpeed,
  speedUnit,
  toUserDistance,
  toUserElevation,
  toUserSpeed,
} from "../api";
import { useEffect, useState } from "react";
import { Card, LightPicker, TabProps } from "./shared";

function Tile({ label, value, unit, tone }: { label: string; value: string; unit?: string; tone?: string }) {
  return (
    <div className={tone ? `tile ${tone}` : "tile"}>
      <div className="tile-label">{label}</div>
      <div className="tile-value">
        {value}
        {unit && <span className="tile-unit">{unit}</span>}
      </div>
    </div>
  );
}

function LightsCard({ state, run }: Pick<TabProps, "state" | "run">) {
  const l = state.lights;
  const [draft, setDraft] = useState({ effect: l.effect, color: l.color });
  useEffect(() => setDraft({ effect: l.effect, color: l.color }), [l.effect, l.color]);
  const dirty = draft.effect !== l.effect || (draft.effect === 1 && draft.color !== l.color);
  const flip = (which: "strip" | "beep", on: boolean) => run(() => api("POST", `/api/lights/${which}`, { on }));
  return (
    <Card title="Treadmill lights">
      <div className="row">
        <LightPicker value={draft} onChange={setDraft} />
        <button className={dirty ? "primary" : undefined} onClick={() => run(() => api("POST", "/api/lights", draft))}>
          Set lights
        </button>
        <span className="grow" />
        <label className="check">
          <input type="checkbox" checked={l.strip} disabled={!l.known} onChange={(e) => flip("strip", e.target.checked)} />
          Light strip on
        </label>
        <label className="check">
          <input type="checkbox" checked={l.beep} disabled={!l.known} onChange={(e) => flip("beep", e.target.checked)} />
          Key beep on
        </label>
      </div>
      <p className="hint">
        The treadmill does not say which colour it is showing, so this is what the app last set. A viewer action
        that changes the lights for a set time goes back to this setting afterwards.
      </p>
    </Card>
  );
}

export function Dashboard({ state, config, run }: TabProps) {
  const u = state.units;
  const connected = state.treadmill.status === "connected";
  const moving = state.speedKmh >= 0.5;
  const speedStep = fromUserSpeed(0.1, u);
  const nudgeSpeed = (d: number) => run(() => api("POST", "/api/treadmill/speed", { delta: d }));
  const nudgeIncline = (d: number) => run(() => api("POST", "/api/treadmill/incline", { delta: d }));
  const goalM = config.overlay.goalDistanceM;
  const goalPct = goalM > 0 ? Math.min(100, (state.distanceM / goalM) * 100) : 0;

  return (
    <>
      <div className="tiles">
        <Tile label="Speed" value={toUserSpeed(state.speedKmh, u).toFixed(1)} unit={speedUnit(u)} />
        <Tile label="Incline" value={state.inclinePct.toFixed(1)} unit="%" />
        <Tile label="Session distance" value={toUserDistance(state.distanceM, u).toFixed(2)} unit={distanceUnit(u)} />
        <Tile
          label={state.hrZone > 0 ? `Heart rate · zone ${state.hrZone}` : "Heart rate"}
          value={state.heartRate > 0 ? String(state.heartRate) : "–"}
          unit="bpm"
          tone={state.hrZone > 0 ? `zone-${state.hrZone}` : undefined}
        />
        <Tile label="Calories" value={Math.round(state.caloriesKcal).toString()} unit="kcal" />
        <Tile label="Pace" value={formatPace(state.speedKmh, u)} unit={`/${distanceUnit(u)}`} />
        <Tile label="Climb" value={toUserElevation(state.elevationM, u).toFixed(0)} unit={elevationUnit(u)} />
        <Tile label="Moving time" value={formatDuration(state.movingSec)} />
        <Tile label="Total distance" value={toUserDistance(state.totalDistanceM, u).toFixed(1)} unit={distanceUnit(u)} />
      </div>

      {goalM > 0 && (
        <div className="goal-row">
          <span>
            {config.overlay.goalLabel || "Goal"}: {toUserDistance(state.distanceM, u).toFixed(2)} of{" "}
            {toUserDistance(goalM, u).toFixed(2)} {distanceUnit(u)}
            {goalPct >= 100 && " · reached!"}
          </span>
          <div className="meter">
            <div className={goalPct >= 100 ? "meter-fill done" : "meter-fill"} style={{ width: `${goalPct}%` }} />
          </div>
        </div>
      )}
      {state.hrGuard && (
        <p className="warn-text">
          Heart rate guard: you’re at or above your limit of {config.limits.heartRateLimit} bpm, so viewers can’t
          raise the speed or incline until it comes back down. Timed effects that made it harder were ended early.
        </p>
      )}

      {(!connected || state.hrm.status === "disconnected") && (
        <div className="row">
          {state.treadmill.status === "disconnected" &&
            (state.treadmill.remembered ? (
              <button
                className="primary"
                onClick={() => run(() => api("POST", "/api/devices/reconnect", { kind: "treadmill" }))}
              >
                Reconnect treadmill ({state.treadmill.remembered})
              </button>
            ) : (
              <span className="hint">No treadmill connected. Connect one on the Devices tab.</span>
            ))}
          {state.treadmill.status === "connecting" && (
            <span className="hint">
              {state.treadmill.retry > 0
                ? `Treadmill connection lost. Reconnecting (attempt ${state.treadmill.retry})…`
                : "Connecting to the treadmill…"}
            </span>
          )}
          {state.hrm.status === "disconnected" && state.hrm.remembered && (
            <button onClick={() => run(() => api("POST", "/api/devices/reconnect", { kind: "hrm" }))}>
              Reconnect heart rate ({state.hrm.remembered})
            </button>
          )}
          {state.hrm.status === "connecting" && (
            <span className="hint">
              {state.hrm.retry > 0
                ? `Heart rate connection lost. Reconnecting (attempt ${state.hrm.retry})…`
                : "Connecting to the heart rate monitor…"}
            </span>
          )}
        </div>
      )}
      {state.treadmill.error && state.treadmill.status === "disconnected" && (
        <p className="bad-text">
          Treadmill: {state.treadmill.error}
          {state.treadmill.retry > 0 && ` Trying again shortly (attempt ${state.treadmill.retry}).`}
        </p>
      )}
      {state.hrm.error && state.hrm.status === "disconnected" && (
        <p className="bad-text">
          Heart rate: {state.hrm.error}
          {state.hrm.retry > 0 && ` Trying again shortly (attempt ${state.hrm.retry}).`}
        </p>
      )}

      <Card
        title="Manual control"
        aside={
          <button onClick={() => run(() => api("POST", "/api/session/reset"))}>Reset session</button>
        }
      >
        <div className="row">
          <span className="row-label">Belt</span>
          <button
            className="primary"
            disabled={!connected || moving || state.countdown > 0}
            onClick={() => run(() => api("POST", "/api/treadmill/start"))}
          >
            {state.countdown > 0 ? `Starting in ${state.countdown}…` : state.paused ? "Resume" : "Start"}
          </button>
          <button disabled={!connected || !moving} onClick={() => run(() => api("POST", "/api/treadmill/pause"))}>
            Pause
          </button>
          <button className="stop" disabled={!connected} onClick={() => run(() => api("POST", "/api/treadmill/stop"))}>
            Stop
          </button>
          <span className="grow" />
          <button
            disabled={!connected || !moving || !!state.program?.cooldown}
            title="Ease the speed and incline down over a few minutes"
            onClick={() => run(() => api("POST", "/api/program/cooldown"))}
          >
            {state.program?.cooldown ? "Cooling down…" : "Cool down"}
          </button>
        </div>
        <div className="row">
          <span className="row-label">Speed</span>
          <button disabled={!connected} onClick={() => nudgeSpeed(-speedStep)}>
            − 0.1 {speedUnit(u)}
          </button>
          <button disabled={!connected} onClick={() => nudgeSpeed(speedStep)}>
            + 0.1 {speedUnit(u)}
          </button>
          <span className="row-label">Incline</span>
          <button disabled={!connected} onClick={() => nudgeIncline(-0.5)}>
            − 0.5 %
          </button>
          <button disabled={!connected} onClick={() => nudgeIncline(0.5)}>
            + 0.5 %
          </button>
        </div>
        <p className="hint">
          Speed and incline changes stay inside the safety limits from Settings. Start begins at the treadmill’s own
          starting speed. Pause is for breaks: it halts the belt but keeps the treadmill’s session, and viewer rewards
          are hidden until you resume. Only you can start, pause or stop the belt; viewers never can. “Cool down”
          steps the speed and incline down over {formatDuration(config.cooldown.durationSec)}, with viewer rewards
          hidden{config.cooldown.stopAtEnd ? ", then stops the belt" : ""}; adjust it on the Programs tab. “Reset
          session” files the session under History and zeroes its distance, time, calories and climb.
        </p>
      </Card>

      {state.lights.available && <LightsCard state={state} run={run} />}

      <Card title="Program">
        {state.program ? (
          <>
            <p className="status">
              <strong>{state.program.name}</strong> · step {state.program.step} of {state.program.steps}
              {state.program.rounds !== 1 &&
                `, round ${state.program.round}${state.program.rounds > 0 ? ` of ${state.program.rounds}` : ""}`}
              {" · "}
              {toUserSpeed(state.program.speedKmh, u).toFixed(1)} {speedUnit(u)}
              {state.program.setIncline && ` at ${state.program.inclinePct.toFixed(1)} %`}
              {" · "}
              {state.program.waiting
                ? "waiting for the belt (press Start)"
                : `${formatDuration(Math.ceil(state.program.remainingSec))} left`}
              {state.program.cooldown && !state.program.hasNext && state.program.stopAtEnd && ", then the belt stops"}
            </p>
            <div className="row">
              <button onClick={() => run(() => api("POST", "/api/program/skip"))}>Skip to next step</button>
              <button onClick={() => run(() => api("POST", "/api/program/stop"))}>
                {state.program.cooldown ? "Cancel cool-down" : "Stop program"}
              </button>
            </div>
          </>
        ) : config.programs.length === 0 ? (
          <p className="hint">Create a timed workout on the Programs tab.</p>
        ) : (
          <div className="row">
            {config.programs.map((p) => (
              <button
                key={p.id}
                disabled={!connected}
                onClick={() => run(() => api("POST", "/api/program/start", { id: p.id }))}
              >
                Run “{p.name}”
              </button>
            ))}
          </div>
        )}
      </Card>

      {state.leaders.length > 0 && (
        <Card title="Top viewers this session">
          <p className="status">
            {state.leaders.map((l, i) => `${i + 1}. ${l.user} (${l.count})`).join("   ")}
          </p>
        </Card>
      )}

      <Card title="Activity">
        {state.log.length === 0 ? (
          <p className="hint">Redemptions and tests will appear here.</p>
        ) : (
          <table className="log">
            <tbody>
              {state.log.map((e, i) => (
                <tr key={e.time + i}>
                  <td className="muted">{new Date(e.time).toLocaleTimeString()}</td>
                  <td>{e.platform}</td>
                  <td>{e.user}</td>
                  <td>{e.action}</td>
                  <td className={e.ok ? "good-text" : "bad-text"}>{e.message}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>
    </>
  );
}
