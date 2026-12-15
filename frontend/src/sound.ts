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
  osc.connect(env).connect(ac.destination);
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
  osc.connect(env).connect(ac.destination);
  osc.start(at);
  osc.stop(at + length + 0.05);
}

/**
 * Plays an alert. `harder` picks a rising pattern (speed or incline went up)
 * or a falling one, so the direction can be heard without looking.
 */
export function playAlert(sound: AlertSound, volume: number, harder: boolean) {
  if (sound === "off" || volume <= 0) return;
  const ac = context();
  if (!ac) return;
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
  }
}

/**
 * Plays an action's sound: a sound file, a built-in sound, or `fallback` when
 * the action has none of its own or its file is gone.
 */
export function playSound(sound: string, fallback: AlertSound, volume: number, harder: boolean) {
  if (volume <= 0) return;
  if (!sound) return playAlert(fallback, volume, harder);
  if (!sound.startsWith(soundFile)) return playAlert(sound as AlertSound, volume, harder);
  const missing = () => playAlert(fallback, volume, harder);
  apiUrl("/api/sounds/" + encodeURIComponent(sound.slice(soundFile.length)))
    .then((url) => {
      const audio = new Audio(url);
      audio.volume = Math.min(1, volume);
      return audio.play();
    })
    .catch(missing);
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
    if (last && enabled) playSound(last.sound ?? "", fallback, volume, last.kind !== "" || last.applied > 0);
  }, [alerts, enabled, fallback, volume]);
}
