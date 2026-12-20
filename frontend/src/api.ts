import { useEffect, useState } from "react";

export type Units = "imperial" | "metric";

export interface DeviceState {
  status: "disconnected" | "connecting" | "connected";
  name: string;
  simulated: boolean;
  error: string;
  /** Name of the last device of this kind, offered for reconnecting; "" if none. */
  remembered: string;
  /** Above zero while reconnecting by itself after a drop: the attempt number. */
  retry: number;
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
  /** Set while connected with something short of full function. */
  notice?: string;
}

/** A viewer action for the overlay to announce. Times are Unix milliseconds. */
export interface Alert {
  id: number;
  atMs: number;
  /** When a timed effect ends; 0 for a lasting change. */
  endsMs: number;
  /** "" for a speed or incline action; "goal", "record" and "light" alerts carry only `text`. */
  kind: "" | "goal" | "record" | "light";
  text: string;
  /** The action's own sound; see `Action.sound`. */
  sound: string;
  platform: string;
  user: string;
  action: string;
  /** What changed (false: speed) and by how much, in percent or km/h. */
  incline: boolean;
  applied: number;
  durationSec: number;
}

/** The interval program in progress. */
export interface ProgramStatus {
  id: string;
  name: string;
  step: number;
  steps: number;
  round: number;
  /** 0: repeats until stopped. */
  rounds: number;
  remainingSec: number;
  /** True while the belt is halted and the step clock stands still. */
  waiting: boolean;
  speedKmh: number;
  inclinePct: number;
  setIncline: boolean;
  lockViewers: boolean;
  /** The cool-down rather than a saved program; stopAtEnd: the belt stops after it. */
  cooldown: boolean;
  stopAtEnd: boolean;
  hasNext: boolean;
  nextSpeedKmh: number;
  nextInclinePct: number;
}

export interface ProgramStep {
  durationSec: number;
  speedKmh: number;
  inclinePct: number;
}

export interface Program {
  id: string;
  name: string;
  steps: ProgramStep[];
  /** 0: repeat until stopped. */
  rounds: number;
  setIncline: boolean;
  lockViewers: boolean;
}

/** One reading within a session. */
export interface SeriesPoint {
  t: number; // Unix seconds
  d: number; // metres since the session began
  s: number; // km/h
  i: number; // percent
  h: number; // bpm, 0 = none
}

export type AlertSound = "off" | "chime" | "blip" | "bell" | "arcade" | "powerup";

export interface Session {
  id: number;
  start: string;
  end: string;
  distanceM: number;
  movingSec: number;
  caloriesKcal: number;
  elevationM: number;
  avgHeartRate: number;
  maxHeartRate: number;
  simulated: boolean;
  /** Walked with test mode on; does not count towards totals and records. */
  test?: boolean;
  /** The Strava activity this session was uploaded as, if it was. */
  stravaId?: number;
}

/** A personal best and the session that holds it. */
export interface Best {
  value: number;
  id: number;
  start: string;
}

export interface Records {
  sessions: number;
  longestM: Best;
  longestSec: Best;
  mostClimbM: Best;
  mostCaloriesKcal: Best;
  bestWeekM: number;
  bestWeekStart: string;
  thisWeekM: number;
  bestDayM: number;
  bestDay: string;
  currentStreak: number;
  bestStreak: number;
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
  showCalories: boolean;
  showElevation: boolean;
  showPace: boolean;
  /** Announce viewer actions, with a countdown for timed ones. */
  showAlerts: boolean;
  /** Colour the heart rate by training zone. */
  heartRateZones: boolean;
  /** A session distance goal with a progress bar; 0 metres means none. */
  showGoal: boolean;
  goalDistanceM: number;
  goalLabel: string;
  showProgram: boolean;
  showLeaderboard: boolean;
  alertSound: AlertSound;
  alertVolume: number;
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
  /** Training zone 1 to 5, or 0 without a heart rate. */
  hrZone: number;
  /** True while the heart rate is over the limit and viewers can't make it harder. */
  hrGuard: boolean;
  caloriesKcal: number;
  /** Metres climbed this session. */
  elevationM: number;
  alerts: Alert[];
  movingSec: number;
  viewerControl: boolean;
  /** Seconds left before a started belt moves; 0 when no countdown is running. */
  countdown: number;
  /** What is walked does not count towards totals and records. */
  testMode: boolean;
  /** Goes up when settings change outside the control panel. */
  configRev: number;
  /** The overlay page shows nothing for now; its sounds still play. */
  overlayHidden: boolean;
  /** Treadmills are connected with UREVO's own protocol. */
  urevoMode: boolean;
  lights: LightState;
  /** Connect to the remembered devices when the app starts. */
  autoReconnect: boolean;
  /** Reconnect by itself after a dropped connection. */
  retryOnDrop: boolean;
  program: ProgramStatus | null;
  /** Viewers with the most actions this session. */
  leaders: { user: string; count: number }[];
  paused: boolean;
  scan: { kind: string; running: boolean; error: string; devices: FoundDevice[] };
  twitch: PlatformStatus;
  kick: PlatformStatus;
  strava: PlatformStatus;
  /** The session in progress, as its ID in the history; 0 before the first step. */
  sessionId: number;
  log: LogEntry[];
  /** Per action ID: whether viewers can use it right now, and if not, why. */
  actions: Record<string, { available: boolean; reason: string }>;
  units: Units;
  overlay: OverlayOptions;
}

export type ActionType = "speed_delta" | "speed_set" | "incline_delta" | "incline_set" | "light";

/** A setting of the treadmill's light strip. The colour ("#rrggbb") only matters for effect 1. */
export interface Light {
  effect: number;
  color: string;
}

export const lightEffects: { id: number; label: string }[] = [
  { id: 1, label: "One colour" },
  { id: 3, label: "Rainbow" },
  { id: 4, label: "Colour gradient" },
  { id: 7, label: "Follow the running belt" },
];

/** What the app knows about the treadmill's light strip and beeper. */
export interface LightState extends Light {
  /** The connected treadmill's lights can be controlled. */
  available: boolean;
  strip: boolean;
  beep: boolean;
  /** False until the treadmill has reported the two switches. */
  known: boolean;
}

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
  /** Twitch triggers; 0 or false means off. */
  bitsMin: number;
  giftMin: number;
  onSub: boolean;
  raidMin: number;
  hypeLevel: number;
  /** What a "light" action sets the light strip to. */
  light: Light;
  /** "" for the overlay's alert sound, an `AlertSound`, or "file:" + a sound file's name. */
  sound: string;
}

export interface Limits {
  minSpeedKmh: number;
  maxSpeedKmh: number;
  minInclinePct: number;
  maxInclinePct: number;
  cooldownSec: number;
  /** Viewers can't make it harder at or above this heart rate; 0 = off. */
  heartRateLimit: number;
}

export interface Profile {
  weightKg: number;
  maxHeartRate: number;
  /** Ignore the treadmill's own calorie count. */
  estimateCalories: boolean;
}

export interface Config {
  units: Units;
  limits: Limits;
  overlay: OverlayOptions;
  actions: Action[];
  profile: Profile;
  chat: { enabled: boolean; announceActions: boolean; announceMilestones: boolean };
  cooldown: { durationSec: number; endSpeedKmh: number; stopAtEnd: boolean };
  strava: { clientId: string; hasSecret: boolean; redirectUri: string; autoUpload: boolean; sportType: "Walk" | "Run" };
  /** Trigger link without the action: append an action ID and "?key=" + triggerKey. */
  triggerUrl: string;
  triggerKey: string;
  /** AI assistant access (the MCP server); changed with POST /api/mcp. */
  mcp: { enabled: boolean; allowLimits: boolean; url: string; guideUrl: string };
  /** Names of the sound files the user added; read-only. */
  sounds: string[];
  closeToTray: boolean;
  /** Play the alert sound in the app when a viewer action lands. */
  appSound: boolean;
  programs: Program[];
  /** Command name to key combination, e.g. { stop: "Ctrl+Alt+S" }. */
  hotkeys: Record<string, string>;
  /** The chat commands the app answers; read-only. */
  chatCommands: string[];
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

/** Absolute URL of an API path, for opening in the system browser. */
export async function apiUrl(path: string): Promise<string> {
  const base = await apiBase();
  return (base || location.origin) + path;
}

/** The current time, ticking four times a second while active. */
export function useNow(active: boolean): number {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const id = setInterval(() => setNow(Date.now()), 250);
    return () => clearInterval(id);
  }, [active]);
  return active ? now : Date.now();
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
export const fromUserDistance = (v: number, u: Units) => v * 1000 * (u === "imperial" ? KM_PER_MILE : 1);

const M_PER_FOOT = 0.3048;
const KG_PER_LB = 0.45359237;
export const elevationUnit = (u: Units) => (u === "imperial" ? "ft" : "m");
export const toUserElevation = (m: number, u: Units) => (u === "imperial" ? m / M_PER_FOOT : m);
export const weightUnit = (u: Units) => (u === "imperial" ? "lb" : "kg");
export const toUserWeight = (kg: number, u: Units) => (u === "imperial" ? kg / KG_PER_LB : kg);
export const fromUserWeight = (v: number, u: Units) => (u === "imperial" ? v * KG_PER_LB : v);

/** Minutes and seconds per mile or kilometre; "–" when hardly moving. */
export function formatPace(speedKmh: number, u: Units): string {
  const speed = toUserSpeed(speedKmh, u);
  if (speed < 0.3) return "–";
  const sec = Math.round(3600 / speed);
  return `${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, "0")}`;
}

/** A change in speed (km/h) or incline (%) as signed text in the user's units. */
export function formatChange(applied: number, incline: boolean, u: Units): string {
  const sign = applied < 0 ? "−" : "+";
  const v = Math.abs(incline ? applied : toUserSpeed(applied, u));
  return `${sign}${v.toFixed(1)} ${incline ? "%" : speedUnit(u)}`;
}

export function formatDuration(sec: number): string {
  const s = Math.floor(sec);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const pad = (n: number) => String(n).padStart(2, "0");
  return h > 0 ? `${h}:${pad(m)}:${pad(s % 60)}` : `${m}:${pad(s % 60)}`;
}
