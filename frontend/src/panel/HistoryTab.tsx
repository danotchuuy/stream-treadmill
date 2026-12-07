import { useCallback, useEffect, useState } from "react";
import {
  api,
  apiUrl,
  distanceUnit,
  elevationUnit,
  formatDuration,
  openExternal,
  Session,
  speedUnit,
  toUserDistance,
  toUserElevation,
  toUserSpeed,
} from "../api";
import { Card, TabProps } from "./shared";

export function HistoryTab({ state, run }: TabProps) {
  const [sessions, setSessions] = useState<Session[] | null>(null);
  const u = state.units;
  const load = useCallback(() => run(async () => setSessions(await api<Session[]>("GET", "/api/history"))), [run]);
  // The session in progress is saved every half minute; keep the list fresh.
  useEffect(() => {
    load();
    const id = setInterval(load, 30_000);
    return () => clearInterval(id);
  }, [load]);

  const real = (sessions ?? []).filter((s) => !s.simulated);
  const sum = (f: (s: Session) => number) => real.reduce((n, s) => n + f(s), 0);
  const avgSpeed = (s: Session) => (s.movingSec > 0 ? toUserSpeed(s.distanceM / 1000 / (s.movingSec / 3600), u) : 0);

  return (
    <>
      <Card
        title="Sessions"
        aside={
          <div className="row tight">
            <button onClick={load}>Refresh</button>
            <button
              disabled={!sessions?.length}
              onClick={() => run(async () => openExternal(await apiUrl("/api/history.csv")))}
            >
              Export as spreadsheet (CSV)
            </button>
          </div>
        }
      >
        <p className="hint">
          A session runs from your first step to “Reset session” on the Dashboard, or to when the app closes. Anything
          under 50 metres is not recorded. The export opens in your browser and downloads a file for Excel or Google
          Sheets.
        </p>
        {sessions === null ? (
          <p className="hint">Loading…</p>
        ) : sessions.length === 0 ? (
          <p className="hint">No sessions yet. Walk a little and they will appear here.</p>
        ) : (
          <table className="log history">
            <thead>
              <tr>
                <th>Date</th>
                <th>Moving time</th>
                <th>Distance ({distanceUnit(u)})</th>
                <th>Avg speed ({speedUnit(u)})</th>
                <th>Calories</th>
                <th>Climb ({elevationUnit(u)})</th>
                <th>Avg / max heart rate</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {sessions.map((s) => (
                <tr key={s.id}>
                  <td>
                    {new Date(s.start).toLocaleString([], { dateStyle: "medium", timeStyle: "short" })}
                    {s.simulated && <span className="tag">simulated</span>}
                  </td>
                  <td>{formatDuration(s.movingSec)}</td>
                  <td>{toUserDistance(s.distanceM, u).toFixed(2)}</td>
                  <td>{avgSpeed(s).toFixed(1)}</td>
                  <td>{Math.round(s.caloriesKcal)}</td>
                  <td>{toUserElevation(s.elevationM, u).toFixed(0)}</td>
                  <td>{s.avgHeartRate > 0 ? `${s.avgHeartRate} / ${s.maxHeartRate}` : "–"}</td>
                  <td>
                    <button
                      className="link"
                      onClick={() => {
                        if (window.confirm("Delete this session from the history?")) {
                          run(async () => {
                            await api("POST", "/api/history/delete", { id: s.id });
                            await load();
                          });
                        }
                      }}
                    >
                      Delete
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
            {real.length > 0 && (
              <tfoot>
                <tr>
                  <td>
                    {real.length} session{real.length === 1 ? "" : "s"}
                  </td>
                  <td>{formatDuration(sum((s) => s.movingSec))}</td>
                  <td>{toUserDistance(sum((s) => s.distanceM), u).toFixed(2)}</td>
                  <td />
                  <td>{Math.round(sum((s) => s.caloriesKcal))}</td>
                  <td>{toUserElevation(sum((s) => s.elevationM), u).toFixed(0)}</td>
                  <td />
                  <td />
                </tr>
              </tfoot>
            )}
          </table>
        )}
      </Card>
    </>
  );
}
