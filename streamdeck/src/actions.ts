import streamDeck, {
  type DialAction,
  type DialDownEvent,
  type DialRotateEvent,
  type DidReceiveSettingsEvent,
  type KeyAction,
  type KeyDownEvent,
  type TouchTapEvent,
  SingletonAction,
  type WillAppearEvent,
  type WillDisappearEvent,
} from "@elgato/streamdeck";

import {
  app,
  type AppState,
  distanceUnit,
  fromUserSpeed,
  speedUnit,
  toggleBelt,
  toUserDistance,
  toUserSpeed,
} from "./app";
import { colors, type Face, renderFace } from "./render";

export const PLUGIN_UUID = "com.danotchuuy.stream-treadmill";

type Settings = { step?: string | number };

interface Definition {
  /** Suffix of the action UUID in manifest.json. */
  id: string;
  /** What the key shows for the current state. */
  face(state: AppState, settings: Settings): Face;
  /** What pressing the key does; absent for display-only keys. */
  press?(state: AppState, settings: Settings): Promise<void>;
}

const connected = (s: AppState) => s.treadmill.status === "connected";
const moving = (s: AppState) => s.speedKmh >= 0.5;

function step(settings: Settings, fallback: number): number {
  const v = typeof settings.step === "number" ? settings.step : parseFloat(settings.step ?? "");
  return Number.isFinite(v) && v > 0 ? v : fallback;
}

function duration(sec: number): string {
  const s = Math.floor(sec);
  const pad = (n: number) => String(n).padStart(2, "0");
  const h = Math.floor(s / 3600);
  return h > 0 ? `${h}:${pad(Math.floor((s % 3600) / 60))}` : `${Math.floor(s / 60)}:${pad(s % 60)}`;
}

/** Minutes and seconds per mile or kilometre; "–" when hardly moving. */
function pace(s: AppState): string {
  const speed = toUserSpeed(s.speedKmh, s);
  if (speed < 0.3) return "–";
  const sec = Math.round(3600 / speed);
  return `${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, "0")}`;
}

function speedNudge(id: string, sign: 1 | -1): Definition {
  return {
    id,
    face: (s, st) => ({
      label: "Speed",
      value: sign > 0 ? "▲" : "▼",
      detail: `${sign > 0 ? "+" : "−"}${step(st, 0.1)} ${speedUnit(s)}`,
      color: colors.accent,
      dim: !connected(s),
    }),
    press: (s, st) => app.post("/api/treadmill/speed", { delta: sign * fromUserSpeed(step(st, 0.1), s) }),
  };
}

function inclineNudge(id: string, sign: 1 | -1): Definition {
  return {
    id,
    face: (s, st) => ({
      label: "Incline",
      value: sign > 0 ? "▲" : "▼",
      detail: `${sign > 0 ? "+" : "−"}${step(st, 0.5)} %`,
      color: colors.accent,
      dim: !connected(s),
    }),
    press: (_s, st) => app.post("/api/treadmill/incline", { delta: sign * step(st, 0.5) }),
  };
}

const definitions: Definition[] = [
  {
    // One key for the belt: shows the speed, and a press pauses a moving
    // belt or starts (resumes) a halted one.
    id: "start",
    face: (s) => {
      const running = moving(s) && !s.paused;
      return {
        label: running ? "❚❚ Pause" : s.paused ? "▶ Resume" : "▶ Start",
        value: toUserSpeed(s.speedKmh, s).toFixed(1),
        detail: speedUnit(s),
        color: running ? colors.good : s.paused ? colors.warn : colors.text,
        dim: !connected(s),
      };
    },
    press: (s) => toggleBelt(s),
  },
  {
    id: "pause",
    face: (s) => ({
      label: "Belt",
      value: "❚❚",
      detail: s.paused ? "Paused" : "Pause",
      color: colors.warn,
      dim: !connected(s) || !moving(s),
    }),
    press: () => app.post("/api/treadmill/pause"),
  },
  {
    id: "stop",
    face: (s) => ({ label: "Belt", value: "■", detail: "Stop", color: colors.bad, dim: !connected(s) }),
    press: () => app.post("/api/treadmill/stop"),
  },
  speedNudge("speed-up", 1),
  speedNudge("speed-down", -1),
  inclineNudge("incline-up", 1),
  inclineNudge("incline-down", -1),
  {
    id: "viewer-control",
    face: (s) => ({
      label: "Viewers",
      value: s.viewerControl ? "ON" : "OFF",
      detail: "control",
      color: s.viewerControl ? colors.good : colors.muted,
    }),
    press: (s) => app.post("/api/viewer-control", { enabled: !s.viewerControl }),
  },
  {
    id: "overlay",
    face: (s) => ({
      label: "Overlay",
      value: s.overlayHidden ? "OFF" : "ON",
      detail: s.overlayHidden ? "hidden" : "shown",
      color: s.overlayHidden ? colors.muted : colors.good,
    }),
    press: (s) => app.post("/api/overlay/hidden", { hidden: !s.overlayHidden }),
  },
  {
    id: "stat-speed",
    face: (s) => ({ label: "Speed", value: toUserSpeed(s.speedKmh, s).toFixed(1), detail: speedUnit(s) }),
  },
  {
    id: "stat-incline",
    face: (s) => ({ label: "Incline", value: s.inclinePct.toFixed(1), detail: "%" }),
  },
  {
    id: "stat-heart-rate",
    face: (s) => ({
      label: "Heart",
      value: s.heartRate > 0 ? String(s.heartRate) : "–",
      detail: "bpm",
      color: colors.bad,
    }),
  },
  {
    id: "stat-distance",
    face: (s) => ({ label: "Distance", value: toUserDistance(s.distanceM, s).toFixed(2), detail: distanceUnit(s) }),
  },
  {
    id: "stat-time",
    face: (s) => ({ label: "Time", value: duration(s.movingSec), detail: "moving" }),
  },
  {
    id: "stat-calories",
    face: (s) => ({ label: "Calories", value: Math.round(s.caloriesKcal ?? 0).toString(), detail: "kcal" }),
  },
  {
    id: "stat-pace",
    face: (s) => ({ label: "Pace", value: pace(s), detail: `/${distanceUnit(s)}` }),
  },
];

const offline: Face = { label: "Treadmill", value: "–", detail: "app closed", dim: true };

/** One Stream Deck action, driven entirely by its definition. */
class TreadmillAction extends SingletonAction<Settings> {
  override readonly manifestId: string;
  private settings = new Map<string, Settings>();
  private drawn = new Map<string, string>();

  constructor(private def: Definition) {
    super();
    this.manifestId = `${PLUGIN_UUID}.${def.id}`;
    app.onChange(() => {
      for (const action of this.actions) if (action.isKey()) void this.draw(action);
    });
  }

  private async draw(action: KeyAction<Settings>): Promise<void> {
    const face = app.state ? this.def.face(app.state, this.settings.get(action.id) ?? {}) : offline;
    const image = renderFace(face);
    // State arrives several times a second; only redraw when the key changes.
    if (this.drawn.get(action.id) === image) return;
    this.drawn.set(action.id, image);
    await action.setImage(image).catch(() => this.drawn.delete(action.id));
  }

  override async onWillAppear(ev: WillAppearEvent<Settings>): Promise<void> {
    this.settings.set(ev.action.id, ev.payload.settings);
    this.drawn.delete(ev.action.id);
    if (ev.action.isKey()) {
      await ev.action.setTitle(""); // the image carries all the text
      await this.draw(ev.action);
    }
  }

  override onWillDisappear(ev: WillDisappearEvent<Settings>): void {
    this.settings.delete(ev.action.id);
    this.drawn.delete(ev.action.id);
  }

  override async onDidReceiveSettings(ev: DidReceiveSettingsEvent<Settings>): Promise<void> {
    this.settings.set(ev.action.id, ev.payload.settings);
    if (ev.action.isKey()) await this.draw(ev.action);
  }

  override async onKeyDown(ev: KeyDownEvent<Settings>): Promise<void> {
    if (!this.def.press) return;
    try {
      if (!app.state) throw new Error("Stream Treadmill is not running");
      await this.def.press(app.state, ev.payload.settings);
    } catch (err) {
      // The app refuses anything outside its safety limits; show that on the key.
      streamDeck.logger.warn(`${this.def.id}: ${err instanceof Error ? err.message : String(err)}`);
      await ev.action.showAlert();
    }
  }
}

interface DialDefinition {
  id: string;
  /** Text for the touch strip, and where the bar sits between 0 and 100. */
  feedback(state: AppState): { title: string; value: string; indicator: number };
  /** Applies a change of the given number of steps. */
  turn(state: AppState, steps: number): Promise<void>;
  /** What pressing the dial or tapping the strip does, if anything. */
  press?(state: AppState): Promise<void>;
  defaultStep: number;
}

const percent = (v: number, min: number, max: number) =>
  max > min ? Math.round(Math.max(0, Math.min(1, (v - min) / (max - min))) * 100) : 0;

const dials: DialDefinition[] = [
  {
    id: "speed-dial",
    defaultStep: 0.1,
    feedback: (s) => ({
      title: s.paused ? "Speed (paused)" : "Speed",
      value: `${toUserSpeed(s.speedKmh, s).toFixed(1)} ${speedUnit(s)}`,
      indicator: percent(s.speedKmh, 0, app.limits?.maxSpeedKmh ?? 10),
    }),
    turn: (s, steps) => app.post("/api/treadmill/speed", { delta: fromUserSpeed(steps, s) }),
    press: (s) => toggleBelt(s),
  },
  {
    id: "incline-dial",
    defaultStep: 0.5,
    feedback: (s) => ({
      title: "Incline",
      value: `${s.inclinePct.toFixed(1)} %`,
      indicator: percent(s.inclinePct, app.limits?.minInclinePct ?? 0, app.limits?.maxInclinePct ?? 10),
    }),
    turn: (_s, steps) => app.post("/api/treadmill/incline", { delta: steps }),
  },
];

/** A Stream Deck + dial with its section of the touch strip. */
class TreadmillDial extends SingletonAction<Settings> {
  override readonly manifestId: string;
  private settings = new Map<string, Settings>();
  private drawn = new Map<string, string>();
  /** Steps turned but not yet sent; a fast spin becomes one request. */
  private pending = 0;
  private sending = false;

  constructor(private def: DialDefinition) {
    super();
    this.manifestId = `${PLUGIN_UUID}.${def.id}`;
    app.onChange(() => {
      for (const action of this.actions) if (action.isDial()) void this.draw(action);
    });
  }

  private async draw(action: DialAction<Settings>): Promise<void> {
    const feedback = app.state
      ? this.def.feedback(app.state)
      : { title: "Treadmill", value: "app closed", indicator: 0 };
    const key = JSON.stringify(feedback);
    if (this.drawn.get(action.id) === key) return;
    this.drawn.set(action.id, key);
    await action.setFeedback(feedback).catch(() => this.drawn.delete(action.id));
  }

  override async onWillAppear(ev: WillAppearEvent<Settings>): Promise<void> {
    this.settings.set(ev.action.id, ev.payload.settings);
    this.drawn.delete(ev.action.id);
    if (ev.action.isDial()) await this.draw(ev.action);
  }

  override onWillDisappear(ev: WillDisappearEvent<Settings>): void {
    this.settings.delete(ev.action.id);
    this.drawn.delete(ev.action.id);
  }

  override onDidReceiveSettings(ev: DidReceiveSettingsEvent<Settings>): void {
    this.settings.set(ev.action.id, ev.payload.settings);
  }

  override async onDialRotate(ev: DialRotateEvent<Settings>): Promise<void> {
    this.pending += ev.payload.ticks * step(ev.payload.settings, this.def.defaultStep);
    if (this.sending) return; // the request in flight will pick this up
    this.sending = true;
    try {
      while (Math.abs(this.pending) > 1e-9) {
        const steps = this.pending;
        this.pending = 0;
        if (!app.state) throw new Error("Stream Treadmill is not running");
        await this.def.turn(app.state, steps);
      }
    } catch (err) {
      this.pending = 0;
      streamDeck.logger.warn(`${this.def.id}: ${err instanceof Error ? err.message : String(err)}`);
      await ev.action.showAlert();
    } finally {
      this.sending = false;
    }
  }

  private async pressed(action: DialAction<Settings>): Promise<void> {
    if (!this.def.press) return;
    try {
      if (!app.state) throw new Error("Stream Treadmill is not running");
      await this.def.press(app.state);
    } catch (err) {
      streamDeck.logger.warn(`${this.def.id}: ${err instanceof Error ? err.message : String(err)}`);
      await action.showAlert();
    }
  }

  override onDialDown(ev: DialDownEvent<Settings>): Promise<void> {
    return this.pressed(ev.action);
  }

  override onTouchTap(ev: TouchTapEvent<Settings>): Promise<void> {
    return this.pressed(ev.action);
  }
}

export function registerActions(): void {
  for (const def of definitions) streamDeck.actions.registerAction(new TreadmillAction(def));
  for (const def of dials) streamDeck.actions.registerAction(new TreadmillDial(def));
}
