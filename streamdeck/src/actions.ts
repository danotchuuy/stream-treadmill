import streamDeck, {
  type DidReceiveSettingsEvent,
  type KeyAction,
  type KeyDownEvent,
  SingletonAction,
  type WillAppearEvent,
  type WillDisappearEvent,
} from "@elgato/streamdeck";

import { app, type AppState, distanceUnit, fromUserSpeed, speedUnit, toUserDistance, toUserSpeed } from "./app";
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
    id: "start",
    face: (s) => ({
      label: "Belt",
      value: "▶",
      detail: s.paused ? "Resume" : "Start",
      color: colors.good,
      dim: !connected(s) || moving(s),
    }),
    press: () => app.post("/api/treadmill/start"),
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

export function registerActions(): void {
  for (const def of definitions) streamDeck.actions.registerAction(new TreadmillAction(def));
}
