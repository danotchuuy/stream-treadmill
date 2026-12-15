import { Fragment, useCallback, useEffect, useMemo, useState } from "react";
import {
  api,
  apiUrl,
  distanceUnit,
  elevationUnit,
  formatDuration,
  openExternal,
  Records,
  SeriesPoint,
  Session,
  speedUnit,
  toUserDistance,
  toUserElevation,
  toUserSpeed,
  Units,
} from "../api";
import { BarChart, chartColors, LineChart, Readout } from "./Charts";
import { Card, TabProps } from "./shared";

type Period = "week" | "month";

/** Distance per week or month for the most recent periods, oldest first. */
function totals(sessions: Session[], period: Period, u: Units) {
  const count = 12;
  const start = (d: Date) => {
    const s = new Date(d.getFullYear(), d.getMonth(), period === "month" ? 1 : d.getDate());
    if (period === "week") s.setDate(s.getDate() - ((s.getDay() + 6) % 7)); // back to Monday
    return s;
  };
  const step = (d: Date, n: number) =>
    period === "month" ? new Date(d.getFullYear(), d.getMonth() + n, 1) : new Date(d.getFullYear(), d.getMonth(), d.getDate() + 7 * n);
  const first = step(start(new Date()), -(count - 1));
  const bars = Array.from({ length: count }, (_, i) => {
    const from = step(first, i);
    return {
      from,
      label: from.toLocaleDateString([], period === "month" ? { month: "short" } : { month: "short", day: "numeric" }),
      value: 0,
      sessions: 0,
      seconds: 0,
    };
  });
  for (const s of sessions) {
    const at = start(new Date(s.start)).getTime();
    const bar = bars.find((b) => b.from.getTime() === at);
    if (!bar) continue;
    bar.value += toUserDistance(s.distanceM, u);
    bar.sessions++;
    bar.seconds += s.movingSec;
  }
  return bars;
}

function SessionCharts({ session, u, run }: { session: Session; u: Units; run: TabProps["run"] }) {
  const [points, setPoints] = useState<SeriesPoint[] | null>(null);
  const [hover, setHover] = useState<number | null>(null);
  useEffect(() => {
    run(async () => setPoints(await api<SeriesPoint[]>("GET", `/api/history/${session.id}/series`)));
  }, [session.id, session.end, run]);
  if (points === null) return <p className="hint">Loading…</p>;
  if (points.length < 2) {
    return <p className="hint">No readings were kept for this session (it was recorded before version 0.3.0, or was very short).</p>;
  }
  const clock = (t: number) => new Date(t * 1000).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
  const hasHeart = points.some((p) => p.h > 0);
  const hasIncline = points.some((p) => p.i !== 0);
  const h = hover !== null && hover < points.length ? points[hover] : null;
  const shared = { breakAfter: 60, xLabel: clock, hover, onHover: setHover };
  return (
    <div className="session-charts">
      <Readout
        idle="Point at a chart to read the values at that moment."
        items={
          h
            ? [
                { value: clock(h.t), label: "" },
                { value: toUserSpeed(h.s, u).toFixed(1), label: speedUnit(u), color: chartColors.speed },
                ...(hasHeart ? [{ value: h.h > 0 ? String(h.h) : "–", label: "bpm", color: chartColors.heart }] : []),
                ...(hasIncline ? [{ value: h.i.toFixed(1), label: "% incline", color: chartColors.incline }] : []),
                { value: toUserDistance(h.d, u).toFixed(2), label: distanceUnit(u) },
              ]
            : []
        }
      />
      <LineChart {...shared} title={`Speed (${speedUnit(u)})`} color={chartColors.speed} fromZero points={points.map((p) => ({ x: p.t, y: toUserSpeed(p.s, u) }))} />
      {hasHeart && (
        <LineChart {...shared} title="Heart rate (bpm)" color={chartColors.heart} points={points.map((p) => ({ x: p.t, y: p.h > 0 ? p.h : null }))} />
      )}
      {hasIncline && (
        <LineChart {...shared} title="Incline (%)" color={chartColors.incline} fromZero points={points.map((p) => ({ x: p.t, y: p.i }))} />
      )}
    </div>
  );
}

function RecordTile({ label, value, unit, note }: { label: string; value: string; unit?: string; note?: string }) {
  return (
    <div className="tile">
      <div className="tile-label">{label}</div>
      <div className="tile-value">
        {value}
        {unit && <span className="tile-unit">{unit}</span>}
      </div>
      <div className="tile-note">{note || "\u00a0"}</div>
    </div>
  );
}

function RecordsCard({ r, u }: { r: Records; u: Units }) {
  const day = (iso: string) => new Date(iso).toLocaleDateString([], { dateStyle: "medium" });
  const days = (n: number) => `${n} day${n === 1 ? "" : "s"}`;
  return (
    <Card title="Records and streaks">
      <div className="tiles records">
        <RecordTile label="Longest session" value={toUserDistance(r.longestM.value, u).toFixed(2)} unit={distanceUnit(u)} note={day(r.longestM.start)} />
        <RecordTile label="Longest time moving" value={formatDuration(r.longestSec.value)} note={day(r.longestSec.start)} />
        <RecordTile label="Best day" value={toUserDistance(r.bestDayM, u).toFixed(2)} unit={distanceUnit(u)} note={day(r.bestDay)} />
        <RecordTile
          label="Best week"
          value={toUserDistance(r.bestWeekM, u).toFixed(2)}
          unit={distanceUnit(u)}
          note={`Week of ${day(r.bestWeekStart)}`}
        />
        <RecordTile
          label="This week"
          value={toUserDistance(r.thisWeekM, u).toFixed(2)}
          unit={distanceUnit(u)}
          note={
            r.thisWeekM >= r.bestWeekM
              ? "Your best week so far"
              : `${toUserDistance(r.bestWeekM - r.thisWeekM, u).toFixed(2)} ${distanceUnit(u)} short of your best`
          }
        />
        <RecordTile
          label="Day streak"
          value={String(r.currentStreak)}
          unit={r.currentStreak === 1 ? "day" : "days"}
          note={`Best: ${days(r.bestStreak)}`}
        />
        {r.mostClimbM.value > 0 && (
          <RecordTile
            label="Most climb"
            value={toUserElevation(r.mostClimbM.value, u).toFixed(0)}
            unit={elevationUnit(u)}
            note={day(r.mostClimbM.start)}
          />
        )}
        {r.mostCaloriesKcal.value > 0 && (
          <RecordTile label="Most calories" value={Math.round(r.mostCaloriesKcal.value).toString()} unit="kcal" note={day(r.mostCaloriesKcal.start)} />
        )}
      </div>
      <p className="hint">
        Simulated and test mode sessions do not count. A streak is days in a row with at least one session; it is still alive
        today if you walked yesterday. Passing your longest session shows a “New record” alert on the overlay.
      </p>
    </Card>
  );
}

export function HistoryTab({ state, config, run }: TabProps) {
  const [sessions, setSessions] = useState<Session[] | null>(null);
  const [records, setRecords] = useState<Records | null>(null);
  const [uploading, setUploading] = useState<number | null>(null);
  const strava = state.strava.state === "connected";
  const [open, setOpen] = useState<number | null>(null);
  const [period, setPeriod] = useState<Period>("week");
  const [hover, setHover] = useState<number | null>(null);
  const u = state.units;
  const load = useCallback(
    () =>
      run(async () => {
        setSessions(await api<Session[]>("GET", "/api/history"));
        setRecords(await api<Records>("GET", "/api/history/records"));
      }),
    [run],
  );
  const upload = (s: Session) => {
    setUploading(s.id);
    run(async () => {
      try {
        await api("POST", `/api/history/${s.id}/strava`);
      } finally {
        setUploading(null);
      }
      await load();
    });
  };
  // The session in progress is saved every half minute; keep the list fresh.
  useEffect(() => {
    load();
    const id = setInterval(load, 30_000);
    return () => clearInterval(id);
  }, [load]);

  const real = useMemo(() => (sessions ?? []).filter((s) => !s.simulated && !s.test), [sessions]);
  const bars = useMemo(() => totals(real, period, u), [real, period, u]);
  const sum = (f: (s: Session) => number) => real.reduce((n, s) => n + f(s), 0);
  const avgSpeed = (s: Session) => (s.movingSec > 0 ? toUserSpeed(s.distanceM / 1000 / (s.movingSec / 3600), u) : 0);
  const hb = hover !== null ? bars[hover] : null;

  return (
    <>
      {real.length > 0 && (
        <Card
          title={`Distance per ${period}`}
          aside={
            <div className="row tight">
              {(["week", "month"] as Period[]).map((p) => (
                <label key={p} className="check">
                  <input type="radio" name="period" checked={period === p} onChange={() => setPeriod(p)} />
                  {p === "week" ? "Weeks" : "Months"}
                </label>
              ))}
            </div>
          }
        >
          <Readout
            idle={`The last twelve ${period}s. Point at a column for its numbers.`}
            items={
              hb
                ? [
                    { value: period === "week" ? `Week of ${hb.label}` : hb.from.toLocaleDateString([], { month: "long", year: "numeric" }), label: "" },
                    { value: hb.value.toFixed(2), label: distanceUnit(u), color: chartColors.distance },
                    { value: String(hb.sessions), label: hb.sessions === 1 ? "session" : "sessions" },
                    { value: formatDuration(hb.seconds), label: "moving" },
                  ]
                : []
            }
          />
          <BarChart title={`Distance (${distanceUnit(u)})`} bars={bars} color={chartColors.distance} hover={hover} onHover={setHover} />
        </Card>
      )}

      {records && records.sessions > 0 && <RecordsCard r={records} u={u} />}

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
          under 50 metres is not recorded. “Activity file” saves one session as a TCX file through your browser, which
          Garmin Connect and most training sites accept under “upload activity”.{" "}
          {strava
            ? `“Upload to Strava” sends a finished session to your Strava account as a ${config.strava.sportType === "Run" ? "run" : "walk"}.`
            : "Connect Strava on the Platforms tab to upload sessions there with one press."}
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
                <Fragment key={s.id}>
                  <tr>
                    <td>
                      {new Date(s.start).toLocaleString([], { dateStyle: "medium", timeStyle: "short" })}
                      {s.simulated && <span className="tag">simulated</span>}
                      {s.test && <span className="tag">test</span>}
                    </td>
                    <td>{formatDuration(s.movingSec)}</td>
                    <td>{toUserDistance(s.distanceM, u).toFixed(2)}</td>
                    <td>{avgSpeed(s).toFixed(1)}</td>
                    <td>{Math.round(s.caloriesKcal)}</td>
                    <td>{toUserElevation(s.elevationM, u).toFixed(0)}</td>
                    <td>{s.avgHeartRate > 0 ? `${s.avgHeartRate} / ${s.maxHeartRate}` : "–"}</td>
                    <td className="actions">
                      <button className="link" aria-expanded={open === s.id} onClick={() => setOpen(open === s.id ? null : s.id)}>
                        {open === s.id ? "Hide charts" : "Charts"}
                      </button>
                      <button
                        className="link"
                        onClick={() => run(async () => openExternal(await apiUrl(`/api/history/${s.id}/activity.tcx`)))}
                      >
                        Activity file
                      </button>
                      {s.stravaId ? (
                        <button className="link" onClick={() => openExternal(`https://www.strava.com/activities/${s.stravaId}`)}>
                          View on Strava
                        </button>
                      ) : (
                        strava && (
                          <button
                            className="link"
                            disabled={uploading !== null || s.id === state.sessionId}
                            title={s.id === state.sessionId ? "Still going: press Reset session on the Dashboard first" : undefined}
                            onClick={() => upload(s)}
                          >
                            {uploading === s.id ? "Uploading…" : "Upload to Strava"}
                          </button>
                        )
                      )}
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
                  {open === s.id && (
                    <tr className="detail">
                      <td colSpan={8}>
                        <SessionCharts session={s} u={u} run={run} />
                      </td>
                    </tr>
                  )}
                </Fragment>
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
