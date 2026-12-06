import { useEffect, useState } from "react";

export type Units = "imperial" | "metric";

export interface DeviceState {
  status: "disconnected" | "connecting" | "connected";
  name: string;
  simulated: boolean;
  error: string;
  /** Name of the last device of this kind, offered for reconnecting; "" if none. */
  remembered: string;
}

export interface FoundDevice {
  address: string;
  name: string;
  rssi: number;
  match: boolean;
}

export interface PlatformStatus {
  state: "disconnected" | "authorizing" | "connecting" | "connected" | "error";
  user: string;
  error: string;
  userCode?: string;
  verifyUrl?: string;
}

export interface LogEntry {
  time: string;
  platform: string;
  user: string;
  action: string;
  ok: boolean;
  message: string;
}

export interface OverlayOptions {
  showSpeed: boolean;
  showDistance: boolean;
  showIncline: boolean;
  showHeartRate: boolean;
  showTotal: boolean;
  showTime: boolean;
  layout: "row" | "column";
  fontFamily: string;
  scale: number;
  textColor: string;
  labelColor: string;
  backgroundColor: string;
  backgroundOpacity: number;
  cornerRadius: number;
  gap: number;
  showLabels: boolean;
  customCss: string;
}

export interface LiveState {
  treadmill: DeviceState;
  hrm: DeviceState;
  speedKmh: number;
  inclinePct: number;
  distanceM: number;
  /** Lifetime distance, kept across sessions. */
  totalDistanceM: number;
  heartRate: number;
  movingSec: number;
  viewerControl: boolean;
  /** Connect to the remembered devices when the app starts. */
  autoReconnect: boolean;
  paused: boolean;
  scan: { kind: string; running: boolean; error: string; devices: FoundDevice[] };
  twitch: PlatformStatus;
  kick: PlatformStatus;
  log: LogEntry[];
  /** Per action ID: whether viewers can use it right now, and if not, why. */
  actions: Record<string, { available: boolean; reason: string }>;
  units: Units;
  overlay: OverlayOptions;
}

export type ActionType = "speed_delta" | "speed_set" | "incline_delta" | "incline_set";

export interface Action {
  id: string;
  name: string;
  enabled: boolean;
  type: ActionType;
  value: number; // km/h or percent
  durationSec: number;
  cooldownSec: number;
  cost: number;
  twitchRewardId: string;
  kickRewardId: string;
}

export interface Limits {
  minSpeedKmh: number;
  maxSpeedKmh: number;
  minInclinePct: number;
  maxInclinePct: number;
  cooldownSec: number;
}

export interface Config {
  units: Units;
  limits: Limits;
  overlay: OverlayOptions;
  actions: Action[];
  twitch: { clientId: string };
  kick: { clientId: string; hasSecret: boolean; redirectUri: string };
  overlayUrl: string;
}

// The desktop window's pages are not served by the local API server, so the
// host tells us where the API lives. In a browser it is same-origin ("").
let basePromise: Promise<string> | undefined;
function apiBase(): Promise<string> {
  basePromise ??= fetch("/bootstrap.json")
    .then((r) => r.json())
    .then((j) => (j.apiBase as string) ?? "")
    .catch(() => "");
  return basePromise;
}

export async function api<T = unknown>(method: "GET" | "POST" | "PUT", path: string, body?: unknown): Promise<T> {
  const base = await apiBase();
  const res = await fetch(base + path, {
    method,
    headers: method === "GET" ? undefined : { "Content-Type": "application/json" },
    body: method === "GET" ? undefined : JSON.stringify(body ?? {}),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error((data as { error?: string }).error ?? `Request failed (${res.status})`);
  return data as T;
}

export interface UpdateStatus {
  current: string;
  latest: string;
  available: boolean;
  notes: string;
  pageUrl: string;
  state: "idle" | "checking" | "downloading" | "restarting" | "error";
  progress: number;
  error: string;
  checked: string;
  canInstall: boolean;
}

/** Update status, refreshed often while an update is in progress. */
export function useUpdateStatus(): [UpdateStatus | null, (s: UpdateStatus) => void] {
  const [status, setStatus] = useState<UpdateStatus | null>(null);
  const busy = status !== null && status.state !== "idle" && status.state !== "error";
  useEffect(() => {
    const load = () => api<UpdateStatus>("GET", "/api/update").then(setStatus, () => {});
    load();
    const id = setInterval(load, busy ? 1000 : 5 * 60 * 1000);
    return () => clearInterval(id);
  }, [busy]);
  return [status, setStatus];
}

/** The diagnostic log as plain text. */
export async function fetchDiagnostics(): Promise<string> {
  const res = await fetch((await apiBase()) + "/api/diagnostics");
  if (!res.ok) throw new Error(`Could not load diagnostics (${res.status})`);
  return res.text();
}

/** Live state from the backend; null until the first update arrives. */
export function useLiveState(): { state: LiveState | null; online: boolean } {
  const [state, setState] = useState<LiveState | null>(null);
  const [online, setOnline] = useState(false);
  useEffect(() => {
    let es: EventSource | undefined;
    let closed = false;
    apiBase().then((base) => {
      if (closed) return;
      es = new EventSource(base + "/api/events");
      es.onmessage = (e) => {
        setState(JSON.parse(e.data));
        setOnline(true);
      };
      es.onerror = () => setOnline(false); // EventSource retries by itself
    });
    return () => {
      closed = true;
      es?.close();
    };
  }, []);
  return { state, online };
}

/** Open a link in the system browser, from the desktop window or a tab. */
export function openExternal(url: string) {
  const rt = (window as unknown as { runtime?: { BrowserOpenURL?: (u: string) => void } }).runtime;
  if (rt?.BrowserOpenURL) rt.BrowserOpenURL(url);
  else window.open(url, "_blank", "noopener");
}

// ---- units ----

const KM_PER_MILE = 1.609344;

export const speedUnit = (u: Units) => (u === "imperial" ? "mph" : "km/h");
export const distanceUnit = (u: Units) => (u === "imperial" ? "mi" : "km");
export const toUserSpeed = (kmh: number, u: Units) => (u === "imperial" ? kmh / KM_PER_MILE : kmh);
export const fromUserSpeed = (v: number, u: Units) => (u === "imperial" ? v * KM_PER_MILE : v);
export const toUserDistance = (m: number, u: Units) => m / 1000 / (u === "imperial" ? KM_PER_MILE : 1);

export function formatDuration(sec: number): string {
  const s = Math.floor(sec);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const pad = (n: number) => String(n).padStart(2, "0");
  return h > 0 ? `${h}:${pad(m)}:${pad(s % 60)}` : `${m}:${pad(s % 60)}`;
}
