// Alert sounds. The built-in ones are synthesised with Web Audio so the app
// ships no audio files; an action can also play a file the user added.
import { useEffect, useRef } from "react";
import { Alert, AlertSound, apiUrl } from "./api";

export const alertSounds: { id: AlertSound; label: string }[] = [
  { id: "off", label: "No sound" },
  { id: "chime", label: "Chime" },
  { id: "blip", label: "Blip" },
  { id: "bell", label: "Bell" },
  { id: "arcade", label: "Arcade" },
  { id: "powerup", label: "Power-up" },
];

/** An action's sound setting that names a sound file starts with this. */
export const soundFile = "file:";

let ctx: AudioContext | undefined;

function context(): AudioContext | undefined {
  try {
    ctx ??= new AudioContext();
    // Browsers keep audio suspended until the page has been interacted with.
    if (ctx.state === "suspended") void ctx.resume();
    return ctx;
  } catch {
    return undefined;
  }
}

// Everything plays through one node, so the level actually produced can be
// measured: that tells a sound the page never made apart from one that
// Windows muted or sent to another device.
let master: GainNode | undefined;
let meter: AnalyserNode | undefined;

function output(ac: AudioContext): AudioNode {
  if (!master || master.context !== ac) {
    master = ac.createGain();
    meter = ac.createAnalyser();
    meter.fftSize = 2048;
    master.connect(meter);
    master.connect(ac.destination);
  }
  return master;
}

export interface SoundCheck {
  /** The loudest sample seen, 0 to 1; 0 means the page produced silence. */
  peak: number;
  /** What the browser says about its audio output, for the diagnostics log. */
  details: string;
}

/** Listens to the output for a moment and reports what was produced. */
export async function checkSound(ms = 900): Promise<SoundCheck> {
  const ac = ctx;
  if (!ac || !meter) return { peak: 0, details: "no audio context" };
  const buf = new Float32Array(meter.fftSize);
  const started = ac.currentTime;
  let peak = 0;
  const end = Date.now() + ms;
  while (Date.now() < end) {
    meter.getFloatTimeDomainData(buf);
    for (const v of buf) peak = Math.max(peak, Math.abs(v));
    await new Promise((r) => setTimeout(r, 40));
  }
  const sink = (ac as unknown as { sinkId?: unknown }).sinkId;
  const details =
    `state=${ac.state} rate=${ac.sampleRate} clock+${(ac.currentTime - started).toFixed(2)}s ` +
    `channels=${ac.destination.channelCount}/${ac.destination.maxChannelCount} ` +
    `latency=${ac.baseLatency ?? "?"}/${(ac as unknown as { outputLatency?: number }).outputLatency ?? "?"} ` +
    `sink=${typeof sink === "string" ? sink || "default" : JSON.stringify(sink ?? "default")} peak=${peak.toFixed(3)}`;
  return { peak, details };
}

// A click anywhere unlocks audio for the rest of the page's life.
if (typeof window !== "undefined") {
  window.addEventListener("pointerdown", () => void context(), { once: true });
}

function tone(ac: AudioContext, type: OscillatorType, freq: number, at: number, length: number, gain: number) {
  const osc = ac.createOscillator();
  const env = ac.createGain();
  osc.type = type;
  osc.frequency.value = freq;
  env.gain.setValueAtTime(0, at);
  env.gain.linearRampToValueAtTime(gain, at + 0.01);
  env.gain.exponentialRampToValueAtTime(0.0001, at + length);
  osc.connect(env).connect(output(ac));
  osc.start(at);
  osc.stop(at + length + 0.05);
}

/** A note that slides from one pitch to another. */
function sweep(ac: AudioContext, type: OscillatorType, from: number, to: number, at: number, length: number, gain: number) {
  const osc = ac.createOscillator();
  const env = ac.createGain();
  osc.type = type;
  osc.frequency.setValueAtTime(from, at);
  osc.frequency.exponentialRampToValueAtTime(to, at + length);
  env.gain.setValueAtTime(0, at);
  env.gain.linearRampToValueAtTime(gain, at + 0.01);
  env.gain.setValueAtTime(gain, at + length * 0.8);
  env.gain.exponentialRampToValueAtTime(0.0001, at + length);
  osc.connect(env).connect(output(ac));
  osc.start(at);
  osc.stop(at + length + 0.05);
}

/** A running audio context, or the reason there is none, in words for the user. */
async function ready(): Promise<AudioContext> {
  const ac = context();
  if (!ac) throw new Error("This window cannot play audio.");
  if (ac.state !== "running") {
    // resume() never settles while the browser is still waiting for a click.
    await Promise.race([ac.resume().catch(() => {}), new Promise((r) => setTimeout(r, 1500))]);
  }
  if (ac.state !== "running") {
    throw new Error("Audio is blocked until this window has been clicked. Click anywhere and try again.");
  }
  return ac;
}

/**
 * Plays a built-in sound. `harder` picks a rising pattern (speed or incline
 * went up) or a falling one, so the direction can be heard without looking.
 * Rejects with a message for the user when nothing could be played.
 */
export async function playAlert(sound: AlertSound, volume: number, harder: boolean): Promise<void> {
  if (sound === "off" || volume <= 0) return;
  const ac = await ready();
  const t = ac.currentTime + 0.02;
  const v = Math.min(1, volume) * 0.5;
  const order = <T,>(notes: T[]) => (harder ? notes : [...notes].reverse());
  switch (sound) {
    case "chime":
      order([659, 880]).forEach((f, i) => tone(ac, "sine", f, t + i * 0.16, 0.5, v));
      break;
    case "blip":
      order([880, 1175]).forEach((f, i) => tone(ac, "square", f, t + i * 0.08, 0.09, v * 0.4));
      break;
    case "bell":
      order([784, 1047]).forEach((f, i) => {
        tone(ac, "sine", f, t + i * 0.3, 1.2, v);
        tone(ac, "sine", f * 2.76, t + i * 0.3, 0.6, v * 0.25);
      });
      break;
    case "arcade":
      order([523, 659, 784, 1047]).forEach((f, i) => tone(ac, "square", f, t + i * 0.07, 0.1, v * 0.35));
      break;
    case "powerup": {
      // Three overlapping slides, each starting higher than the last.
      const starts = order([220, 330, 495]);
      starts.forEach((f, i) => sweep(ac, "square", f, harder ? f * 3 : f / 3, t + i * 0.13, 0.22, v * 0.3));
      break;
    }
    default:
      throw new Error(`Unknown sound “${sound}”.`);
  }
}

/** Plays one of the user's sound files. */
async function playFile(name: string, volume: number): Promise<void> {
  const url = await apiUrl("/api/sounds/" + encodeURIComponent(name));
  const gain = Math.min(1, volume);
  try {
    // Fetched and decoded here rather than left to an <audio> element, so
    // it plays through the same output as the built-in sounds and a missing
    // or broken file is reported instead of staying silent.
    const res = await fetch(url);
    if (!res.ok) throw new Error(res.status === 404 ? "the file is no longer there" : `the app answered ${res.status}`);
    const data = await res.arrayBuffer();
    const ac = await ready();
    const buffer = await ac.decodeAudioData(data);
    const source = ac.createBufferSource();
    const level = ac.createGain();
    source.buffer = buffer;
    level.gain.value = gain;
    source.connect(level).connect(output(ac));
    source.start();
  } catch (first) {
    // An audio element can still play some files Web Audio cannot decode.
    try {
      const audio = new Audio(url);
      audio.volume = gain;
      await audio.play();
    } catch {
      const why = first instanceof Error ? first.message : String(first);
      throw new Error(`The sound file “${name}” could not be played: ${why}`);
    }
  }
}

/**
 * Plays an action's sound: a sound file, a built-in sound, or `fallback` when
 * the action has none of its own. When a file cannot be played the fallback
 * plays instead and the promise rejects with the reason.
 */
export async function playSound(sound: string, fallback: AlertSound, volume: number, harder: boolean): Promise<void> {
  if (volume <= 0) return;
  if (!sound) return playAlert(fallback, volume, harder);
  if (!sound.startsWith(soundFile)) return playAlert(sound as AlertSound, volume, harder);
  try {
    await playFile(sound.slice(soundFile.length), volume);
  } catch (e) {
    await playAlert(fallback, volume, harder).catch(() => {});
    throw e;
  }
}

/**
 * Plays a sound for an alert that arrives after the page loaded: the action's
 * own, or `fallback` when it has none.
 */
export function useAlertSound(alerts: Alert[], enabled: boolean, fallback: AlertSound, volume: number) {
  const seen = useRef<number | null>(null);
  useEffect(() => {
    const newest = alerts.reduce((m, a) => Math.max(m, a.id), 0);
    // Alerts already there on load are old news. A newest ID that went
    // down means the app restarted and is counting from one again.
    if (seen.current === null || newest < seen.current) {
      seen.current = newest;
      return;
    }
    const fresh = alerts.filter((a) => a.id > seen.current!);
    seen.current = newest;
    const last = fresh[fresh.length - 1];
    if (last && enabled) {
      // Nobody is watching for an error here; the fallback has already played.
      playSound(last.sound ?? "", fallback, volume, last.kind !== "" || last.applied > 0).catch(() => {});
    }
  }, [alerts, enabled, fallback, volume]);
}
