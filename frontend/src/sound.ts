// Alert sounds, synthesised with Web Audio so the app ships no audio files.
import { useEffect, useRef } from "react";
import { Alert, AlertSound } from "./api";

export const alertSounds: { id: AlertSound; label: string }[] = [
  { id: "off", label: "No sound" },
  { id: "chime", label: "Chime" },
  { id: "blip", label: "Blip" },
  { id: "bell", label: "Bell" },
  { id: "arcade", label: "Arcade" },
];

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
  }
}

/** Plays the sound once for each alert that arrives after the page loaded. */
export function useAlertSound(alerts: Alert[], sound: AlertSound, volume: number) {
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
    if (fresh.length > 0) playAlert(sound, volume, fresh[fresh.length - 1].kind !== "" || fresh[fresh.length - 1].applied > 0);
  }, [alerts, sound, volume]);
}
