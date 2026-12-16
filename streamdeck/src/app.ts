// Talks to the Stream Treadmill desktop app over its local HTTP API.

export const BASE_URL = "http://127.0.0.1:47821";

/** The parts of the app's live state the plugin uses. */
export interface AppState {
  treadmill: { status: "disconnected" | "connecting" | "connected" };
  speedKmh: number;
  inclinePct: number;
  distanceM: number;
  heartRate: number;
  /** Session calories; absent with app versions before 0.2.0. */
  caloriesKcal?: number;
  movingSec: number;
  viewerControl: boolean;
  /** The overlay is hidden on the stream; absent with app versions before 0.6.3. */
  overlayHidden?: boolean;
  paused: boolean;
  units: "imperial" | "metric";
}

/** The app's safety limits, used to scale the dial indicator bars. */
export interface Limits {
  minSpeedKmh: number;
  maxSpeedKmh: number;
  minInclinePct: number;
  maxInclinePct: number;
}

type Listener = () => void;

class AppClient {
  /** Latest state, or null while the desktop app is not reachable. */
  state: AppState | null = null;
  /** Null until first loaded; refreshed whenever the app reconnects. */
  limits: Limits | null = null;
  private listeners: Listener[] = [];

  onChange(fn: Listener): void {
    this.listeners.push(fn);
  }

  private set(state: AppState | null): void {
    this.state = state;
    for (const fn of this.listeners) fn();
  }

  /** Follows the app's server-sent event stream forever, reconnecting as needed. */
  async run(): Promise<void> {
    setInterval(() => void (this.state && this.loadLimits()), 60_000);
    for (;;) {
      try {
        const res = await fetch(BASE_URL + "/api/events", { headers: { Accept: "text/event-stream" } });
        if (!res.ok || !res.body) throw new Error(`HTTP ${res.status}`);
        void this.loadLimits();
        const decoder = new TextDecoder();
        let buffer = "";
        for await (const chunk of res.body) {
          buffer += decoder.decode(chunk, { stream: true });
          let end: number;
          while ((end = buffer.indexOf("\n\n")) >= 0) {
            const event = buffer.slice(0, end);
            buffer = buffer.slice(end + 2);
            if (event.startsWith("data: ")) this.set(JSON.parse(event.slice(6)) as AppState);
          }
        }
      } catch {
        // The app is closed or restarting; fall through and retry.
      }
      if (this.state !== null) this.set(null);
      await new Promise((r) => setTimeout(r, 2000));
    }
  }

  private async loadLimits(): Promise<void> {
    try {
      const res = await fetch(BASE_URL + "/api/config", { signal: AbortSignal.timeout(8000) });
      if (res.ok) this.limits = ((await res.json()) as { limits: Limits }).limits;
    } catch {
      // Keep the previous limits; the bars are only a visual aid.
    }
  }

  /** Sends a command; rejects with the app's own error message on failure. */
  async post(path: string, body: unknown = {}): Promise<void> {
    const res = await fetch(BASE_URL + path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(8000),
    });
    if (!res.ok) {
      const data = (await res.json().catch(() => ({}))) as { error?: string };
      throw new Error(data.error ?? `HTTP ${res.status}`);
    }
  }
}

export const app = new AppClient();

/** Pauses a moving belt; starts or resumes a halted one. */
export function toggleBelt(s: AppState): Promise<void> {
  const running = s.speedKmh >= 0.5 && !s.paused;
  return app.post(running ? "/api/treadmill/pause" : "/api/treadmill/start");
}

// ---- units ----

const KM_PER_MILE = 1.609344;
export const speedUnit = (s: AppState) => (s.units === "imperial" ? "mph" : "km/h");
export const distanceUnit = (s: AppState) => (s.units === "imperial" ? "mi" : "km");
export const toUserSpeed = (kmh: number, s: AppState) => (s.units === "imperial" ? kmh / KM_PER_MILE : kmh);
export const fromUserSpeed = (v: number, s: AppState) => (s.units === "imperial" ? v * KM_PER_MILE : v);
export const toUserDistance = (m: number, s: AppState) => m / 1000 / (s.units === "imperial" ? KM_PER_MILE : 1);
