import { useEffect, useState } from "react";
import { api, Config, formatDuration, fromUserSpeed, Program, ProgramStep, speedUnit, toUserSpeed } from "../api";
import { Card, Num, TabProps } from "./shared";

/** Total length of a program in seconds; null when it repeats until stopped. */
function totalSeconds(p: Program): number | null {
  return p.rounds === 0 ? null : p.rounds * p.steps.reduce((n, s) => n + s.durationSec, 0);
}

export function ProgramsTab({ state, config, setConfig, run }: TabProps) {
  const [draft, setDraft] = useState<Program[]>(config.programs);
  const [cool, setCool] = useState(config.cooldown);
  useEffect(() => setDraft(config.programs), [config.programs]);
  useEffect(() => setCool(config.cooldown), [config.cooldown]);
  const dirty =
    JSON.stringify(draft) !== JSON.stringify(config.programs) || JSON.stringify(cool) !== JSON.stringify(config.cooldown);
  const u = config.units;
  const running = state.program;

  const patch = (id: string, p: Partial<Program>) => setDraft(draft.map((x) => (x.id === id ? { ...x, ...p } : x)));
  const patchStep = (prog: Program, i: number, p: Partial<ProgramStep>) =>
    patch(prog.id, { steps: prog.steps.map((s, j) => (j === i ? { ...s, ...p } : s)) });
  const save = () => run(async () => setConfig(await api<Config>("PUT", "/api/config", { ...config, programs: draft, cooldown: cool })));
  const add = () =>
    setDraft([
      ...draft,
      {
        id: crypto.randomUUID(),
        name: "New program",
        rounds: 1,
        setIncline: false,
        lockViewers: false,
        steps: [{ durationSec: 300, speedKmh: fromUserSpeed(2.5, u), inclinePct: 0 }],
      },
    ]);

  return (
    <>
      <p className="hint">
        A program is a timed workout: the app sets each step’s speed in turn, inside your safety limits. It never
        starts the belt. Press Start yourself; the program’s clock runs only while the belt is moving, so Pause
        pauses the program too, and Stop ends it. Timed viewer rewards ride on top of a step and are undone back to
        it; lasting viewer changes hold until the next step begins.
      </p>
      {draft.map((p) => {
        const total = totalSeconds(p);
        const isRunning = running?.id === p.id;
        return (
          <Card
            key={p.id}
            title={p.name || "Untitled"}
            aside={
              <span className="muted">
                {total === null ? "Repeats until stopped" : `${formatDuration(total)} in total`}
              </span>
            }
          >
            <div className="row">
              <label className="field grow">
                Name
                <input type="text" maxLength={60} value={p.name} onChange={(e) => patch(p.id, { name: e.target.value })} />
              </label>
              <label className="field">
                Rounds (0 = until stopped)
                <Num value={p.rounds} min={0} onChange={(v) => patch(p.id, { rounds: Math.max(0, Math.round(v)) })} />
              </label>
            </div>
            <div className="row">
              <label className="check">
                <input type="checkbox" checked={p.setIncline} onChange={(e) => patch(p.id, { setIncline: e.target.checked })} />
                Also set the incline (motorised incline only)
              </label>
              <label className="check">
                <input type="checkbox" checked={p.lockViewers} onChange={(e) => patch(p.id, { lockViewers: e.target.checked })} />
                Hide viewer rewards while it runs
              </label>
            </div>
            <table className="log steps">
              <thead>
                <tr>
                  <th>Step</th>
                  <th>Minutes</th>
                  <th>Seconds</th>
                  <th>Speed ({speedUnit(u)})</th>
                  {p.setIncline && <th>Incline (%)</th>}
                  <th />
                </tr>
              </thead>
              <tbody>
                {p.steps.map((s, i) => (
                  <tr key={i}>
                    <td>{i + 1}</td>
                    <td>
                      <Num
                        label={`Step ${i + 1} minutes`}
                        min={0}
                        value={Math.floor(s.durationSec / 60)}
                        onChange={(v) => patchStep(p, i, { durationSec: Math.max(0, Math.round(v)) * 60 + (s.durationSec % 60) })}
                      />
                    </td>
                    <td>
                      <Num
                        label={`Step ${i + 1} seconds`}
                        min={0}
                        value={s.durationSec % 60}
                        onChange={(v) =>
                          patchStep(p, i, { durationSec: Math.floor(s.durationSec / 60) * 60 + Math.min(59, Math.max(0, Math.round(v))) })
                        }
                      />
                    </td>
                    <td>
                      <Num
                        label={`Step ${i + 1} speed`}
                        step={0.1}
                        min={0}
                        value={toUserSpeed(s.speedKmh, u)}
                        onChange={(v) => patchStep(p, i, { speedKmh: fromUserSpeed(Math.max(0, v), u) })}
                      />
                    </td>
                    {p.setIncline && (
                      <td>
                        <Num label={`Step ${i + 1} incline`} step={0.5} value={s.inclinePct} onChange={(v) => patchStep(p, i, { inclinePct: v })} />
                      </td>
                    )}
                    <td>
                      <button
                        className="link"
                        disabled={p.steps.length === 1}
                        onClick={() => patch(p.id, { steps: p.steps.filter((_, j) => j !== i) })}
                      >
                        Remove
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            <div className="row">
              <button onClick={() => patch(p.id, { steps: [...p.steps, { ...p.steps[p.steps.length - 1] }] })}>Add step</button>
              {isRunning ? (
                <button onClick={() => run(() => api("POST", "/api/program/stop"))}>Stop program</button>
              ) : (
                <button
                  className="primary"
                  disabled={dirty || state.treadmill.status !== "connected"}
                  onClick={() => run(() => api("POST", "/api/program/start", { id: p.id }))}
                >
                  Run this program
                </button>
              )}
              <span className="grow" />
              <button className="danger" onClick={() => setDraft(draft.filter((x) => x.id !== p.id))}>
                Remove program
              </button>
            </div>
          </Card>
        );
      })}
      <Card title="Cool-down" aside={<span className="muted">The “Cool down” button on the Dashboard</span>}>
        <div className="row">
          <label className="field">
            Lasts (minutes)
            <Num
              step={0.5}
              min={0.5}
              value={cool.durationSec / 60}
              onChange={(v) => setCool({ ...cool, durationSec: Math.round(Math.min(30, Math.max(0.5, v)) * 60) })}
            />
          </label>
          <label className="field">
            Ends at ({speedUnit(u)})
            <Num
              step={0.1}
              min={0}
              value={toUserSpeed(cool.endSpeedKmh, u)}
              onChange={(v) => setCool({ ...cool, endSpeedKmh: fromUserSpeed(Math.max(0, v), u) })}
            />
          </label>
          <label className="check">
            <input type="checkbox" checked={cool.stopAtEnd} onChange={(e) => setCool({ ...cool, stopAtEnd: e.target.checked })} />
            Stop the belt when it is over
          </label>
        </div>
        <p className="hint">
          From whatever speed you are at, the app steps down to the end speed about every half minute, and lowers the
          incline to level on a treadmill with a motorised incline. Viewer rewards are hidden meanwhile and timed
          effects end. It never goes below your minimum speed from Settings, and never speeds you up. You can also
          bind it to a keyboard shortcut in Settings.
        </p>
      </Card>
      <div className="row sticky">
        <button onClick={add}>Add program</button>
        <span className="grow" />
        {dirty && <span className="muted">Unsaved changes</span>}
        <button
          disabled={!dirty}
          onClick={() => {
            setDraft(config.programs);
            setCool(config.cooldown);
          }}
        >
          Discard
        </button>
        <button className="primary" disabled={!dirty} onClick={save}>
          Save programs
        </button>
      </div>
    </>
  );
}
