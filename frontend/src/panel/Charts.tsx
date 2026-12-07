// Small SVG charts for the History tab. One measure per chart (never two
// scales on one plot); a shared hover position gives one readout for all.
import { PointerEvent } from "react";

/** Series colours for the dark panel surface; fixed per measure. */
export const chartColors = { speed: "#338ced", heart: "#e76624", incline: "#00a888", distance: "#338ced" };

const W = 720;
const PAD = { left: 44, right: 12, top: 8, bottom: 20 };

/** Round axis ticks covering lo..hi: steps of 1, 2 or 5 times a power of ten. */
export function niceTicks(lo: number, hi: number, count = 3): number[] {
  if (hi <= lo) hi = lo + 1;
  const raw = (hi - lo) / count;
  const mag = Math.pow(10, Math.floor(Math.log10(raw)));
  const step = [1, 2, 5, 10].map((m) => m * mag).find((s) => s >= raw)!;
  const first = Math.floor(lo / step) * step;
  const ticks: number[] = [];
  for (let v = first; v < hi + step * 0.999; v += step) ticks.push(Math.round(v / step) * step);
  return ticks;
}

const tickText = (v: number) => (Math.abs(v) >= 100 || Number.isInteger(v) ? v.toFixed(0) : v.toFixed(1));

/** Index of the item whose x is nearest the pointer. */
function nearest(e: PointerEvent<SVGElement>, xs: number[]): number {
  const box = e.currentTarget.getBoundingClientRect();
  const x = ((e.clientX - box.left) / box.width) * W;
  let best = 0;
  xs.forEach((v, i) => {
    if (Math.abs(v - x) < Math.abs(xs[best] - x)) best = i;
  });
  return best;
}

export interface LinePoint {
  x: number; // any monotonic scale, e.g. Unix seconds
  y: number | null; // null: no reading
}

/**
 * A single-series line over time. `breakAfter` splits the line where two
 * readings are further apart than that, so a pause shows as a gap.
 */
export function LineChart(props: {
  title: string;
  points: LinePoint[];
  color: string;
  fromZero?: boolean;
  breakAfter: number;
  xLabel: (x: number) => string;
  hover: number | null;
  onHover: (i: number | null) => void;
}) {
  const H = 132;
  const { points } = props;
  const ys = points.map((p) => p.y).filter((y): y is number => y !== null);
  if (points.length < 2 || ys.length === 0) return null;
  const ticks = niceTicks(props.fromZero ? 0 : Math.min(...ys), Math.max(...ys));
  const [y0, y1] = [ticks[0], ticks[ticks.length - 1]];
  const [x0, x1] = [points[0].x, points[points.length - 1].x];
  const sx = (x: number) => PAD.left + ((x - x0) / (x1 - x0 || 1)) * (W - PAD.left - PAD.right);
  const sy = (y: number) => H - PAD.bottom - ((y - y0) / (y1 - y0)) * (H - PAD.top - PAD.bottom);
  const base = H - PAD.bottom;

  // Split into unbroken runs, each drawn as a line with a faint wash below.
  const runs: { x: number; y: number }[][] = [];
  let run: { x: number; y: number }[] = [];
  points.forEach((p, i) => {
    const gap = i > 0 && p.x - points[i - 1].x > props.breakAfter;
    if ((p.y === null || gap) && run.length) {
      runs.push(run);
      run = [];
    }
    if (p.y !== null) run.push({ x: sx(p.x), y: sy(p.y) });
  });
  if (run.length) runs.push(run);
  const line = (r: { x: number; y: number }[]) => r.map((p, i) => `${i ? "L" : "M"}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join("");

  const xs = points.map((p) => sx(p.x));
  const h = props.hover !== null && props.hover < points.length ? points[props.hover] : null;
  return (
    <figure className="chart">
      <figcaption>{props.title}</figcaption>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={props.title}
        onPointerMove={(e) => props.onHover(nearest(e, xs))}
        onPointerLeave={() => props.onHover(null)}
      >
        {ticks.map((t) => (
          <g key={t}>
            <line className="grid" x1={PAD.left} x2={W - PAD.right} y1={sy(t)} y2={sy(t)} />
            <text className="tick" x={PAD.left - 8} y={sy(t) + 4} textAnchor="end">
              {tickText(t)}
            </text>
          </g>
        ))}
        {[x0, (x0 + x1) / 2, x1].map((x, i) => (
          <text key={i} className="tick" x={sx(x)} y={H - 4} textAnchor={i === 0 ? "start" : i === 1 ? "middle" : "end"}>
            {props.xLabel(x)}
          </text>
        ))}
        {runs.map((r, i) => (
          <g key={i}>
            <path d={`${line(r)}L${r[r.length - 1].x.toFixed(1)},${base}L${r[0].x.toFixed(1)},${base}Z`} fill={props.color} opacity={0.1} />
            <path d={line(r)} fill="none" stroke={props.color} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
          </g>
        ))}
        {h && (
          <>
            <line className="crosshair" x1={sx(h.x)} x2={sx(h.x)} y1={PAD.top} y2={base} />
            {h.y !== null && <circle className="marker" cx={sx(h.x)} cy={sy(h.y)} r={5} fill={props.color} />}
          </>
        )}
        <rect x={0} y={0} width={W} height={H} fill="transparent" />
      </svg>
    </figure>
  );
}

/** Columns for totals per period. The hovered column is reported upward. */
export function BarChart(props: {
  title: string;
  bars: { label: string; value: number }[];
  color: string;
  hover: number | null;
  onHover: (i: number | null) => void;
}) {
  const H = 170;
  const { bars } = props;
  const ticks = niceTicks(0, Math.max(...bars.map((b) => b.value), 0.1));
  const top = ticks[ticks.length - 1];
  const band = (W - PAD.left - PAD.right) / bars.length;
  const width = Math.min(24, band - 2);
  const base = H - PAD.bottom;
  const sy = (v: number) => base - (v / top) * (base - PAD.top);
  const cx = (i: number) => PAD.left + band * (i + 0.5);
  // Label every bar when they fit, otherwise every other one.
  const every = band < 46 ? 2 : 1;
  return (
    <figure className="chart">
      <figcaption>{props.title}</figcaption>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={props.title}
        onPointerMove={(e) => props.onHover(nearest(e, bars.map((_, i) => cx(i))))}
        onPointerLeave={() => props.onHover(null)}
      >
        {ticks.map((t) => (
          <g key={t}>
            <line className="grid" x1={PAD.left} x2={W - PAD.right} y1={sy(t)} y2={sy(t)} />
            <text className="tick" x={PAD.left - 8} y={sy(t) + 4} textAnchor="end">
              {tickText(t)}
            </text>
          </g>
        ))}
        {bars.map((b, i) => {
          const h = base - sy(b.value);
          const r = Math.min(4, h, width / 2);
          const x = cx(i) - width / 2;
          return (
            <g key={i} opacity={props.hover === null || props.hover === i ? 1 : 0.55}>
              {h > 0.5 && (
                // Rounded at the data end, square on the baseline.
                <path
                  d={`M${x},${base}V${base - h + r}Q${x},${base - h} ${x + r},${base - h}H${x + width - r}Q${x + width},${base - h} ${x + width},${base - h + r}V${base}Z`}
                  fill={props.color}
                />
              )}
              {(bars.length - 1 - i) % every === 0 && (
                <text className="tick" x={cx(i)} y={H - 4} textAnchor="middle">
                  {b.label}
                </text>
              )}
            </g>
          );
        })}
        <rect x={0} y={0} width={W} height={H} fill="transparent" />
      </svg>
    </figure>
  );
}

/** One line of values for the hovered position: value first, then its name. */
export function Readout({ items, idle }: { items: { value: string; label: string; color?: string }[]; idle: string }) {
  return (
    <p className="readout">
      {items.length === 0 ? (
        <span className="muted">{idle}</span>
      ) : (
        items.map((it) => (
          <span key={it.label} className="readout-item">
            {it.color && <span className="key" style={{ background: it.color }} />}
            <strong>{it.value}</strong> {it.label}
          </span>
        ))
      )}
    </p>
  );
}
