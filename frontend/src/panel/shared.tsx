import { ReactNode } from "react";
import { Config, LiveState, UpdateStatus } from "../api";
import type { Run } from "./main";

export interface TabProps {
  state: LiveState;
  config: Config;
  setConfig: (c: Config) => void;
  run: Run;
  update: UpdateStatus | null;
  setUpdate: (s: UpdateStatus) => void;
}

export function Card({ title, children, aside }: { title: string; children: ReactNode; aside?: ReactNode }) {
  return (
    <section className="card">
      <div className="card-head">
        <h2>{title}</h2>
        {aside}
      </div>
      {children}
    </section>
  );
}

export function StatusDot({ status }: { status: string }) {
  const tone = status === "connected" ? "good" : status === "error" ? "bad" : status === "disconnected" ? "idle" : "busy";
  return <span className={`dot ${tone}`} aria-hidden />;
}

/** Number input that tolerates half-typed values like "" or "1.". */
export function Num(props: {
  value: number;
  onChange: (v: number) => void;
  step?: number;
  min?: number;
  width?: number;
  label?: string;
}) {
  return (
    <input
      type="number"
      aria-label={props.label}
      step={props.step ?? 1}
      min={props.min}
      style={{ width: props.width ?? 80 }}
      value={Number.isFinite(props.value) ? Math.round(props.value * 100) / 100 : ""}
      onChange={(e) => {
        const v = parseFloat(e.target.value);
        props.onChange(Number.isFinite(v) ? v : 0);
      }}
    />
  );
}
