import { useEffect, useRef, useState } from "react";
import { Action, ActionType, api, Config, fromUserSpeed, speedUnit, toUserSpeed } from "../api";
import { alertSounds, checkSound, playSound, soundFile } from "../sound";
import { Card, LightPicker, Num, StatusDot, TabProps } from "./shared";

/** A file's contents as base64, for sending in a JSON request. */
function readBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).replace(/^[^,]*,/, ""));
    reader.onerror = () => reject(new Error("That file could not be read."));
    reader.readAsDataURL(file);
  });
}

const typeLabels: Record<ActionType, string> = {
  speed_delta: "Change speed by",
  speed_set: "Set speed to",
  incline_delta: "Change incline by",
  incline_set: "Set incline to",
  light: "Set the lights to",
};

export function ActionsTab({ state, config, setConfig, run }: TabProps) {
  const [draft, setDraft] = useState<Action[]>(config.actions);
  useEffect(() => setDraft(config.actions), [config.actions]);
  const dirty = JSON.stringify(draft) !== JSON.stringify(config.actions);
  const u = config.units;

  const patch = (id: string, p: Partial<Action>) => setDraft(draft.map((a) => (a.id === id ? { ...a, ...p } : a)));
  const save = () =>
    run(async () => setConfig(await api<Config>("PUT", "/api/config", { ...config, actions: draft })));
  const add = () =>
    setDraft([
      ...draft,
      {
        id: crypto.randomUUID(),
        name: "New treadmill action",
        enabled: true,
        type: "speed_delta",
        value: fromUserSpeed(0.5, u),
        durationSec: 60,
        cooldownSec: 30,
        cost: 500,
        twitchRewardId: "",
        kickRewardId: "",
        bitsMin: 0,
        giftMin: 0,
        onSub: false,
        raidMin: 0,
        hypeLevel: 0,
        light: { effect: 1, color: "#ff0000" },
        sound: "",
      },
    ]);
  // Sound files are kept apart from the config so that adding one does not
  // throw away unsaved edits to the actions.
  const [sounds, setSounds] = useState<string[]>(config.sounds);
  useEffect(() => setSounds(config.sounds), [config.sounds]);
  const picker = useRef<HTMLInputElement>(null);
  const uploadFor = useRef("");
  const upload = (file: File) =>
    run(async () => {
      if (file.size > 5 * 1024 * 1024) throw new Error("That file is too large; sound files can be up to 5 MB.");
      const res = await api<{ name: string; config: Config }>("POST", "/api/sounds", {
        name: file.name,
        data: await readBase64(file),
      });
      setSounds(res.config.sounds);
      const id = uploadFor.current;
      if (id) setDraft((d) => d.map((x) => (x.id === id ? { ...x, sound: soundFile + res.name } : x)));
    });
  const removeSound = (name: string) =>
    run(async () => setSounds((await api<Config>("POST", "/api/sounds/remove", { name })).sounds));
  // Says why when there is nothing to hear, instead of a button that does nothing.
  const preview = (a: Action) =>
    run(async () => {
      const volume = config.overlay.alertVolume;
      if (volume <= 0) {
        throw new Error("The alert volume on the Overlay tab is at 0%, so nothing can be heard. Turn it up there.");
      }
      if (a.sound === "" && config.overlay.alertSound === "off") {
        throw new Error(
          "This action uses the overlay’s alert sound, and that is set to “No sound” on the Overlay tab. " +
            "Choose a sound for this action here, or an alert sound there.",
        );
      }
      await playSound(a.sound, config.overlay.alertSound, volume, !a.type.endsWith("_delta") || a.value >= 0);
      await verify(a.sound || config.overlay.alertSound, a.id);
    });
  // After a preview: measure what the page really produced, note it in the
  // diagnostics log, and say where to look if it was not heard.
  const [heard, setHeard] = useState({ at: "", text: "" });
  const verify = async (what: string, at: string) => {
    const check = await checkSound();
    void api("POST", "/api/diagnostics/note", { text: `sound preview ${what}: ${check.details}` }).catch(() => {});
    if (check.peak < 0.001) {
      throw new Error(
        "The sound was started but this window produced only silence. Please send the Diagnostics log from Settings.",
      );
    }
    setHeard({
      at,
      text:
        `The sound was played at ${Math.round(check.peak * 100)}% level. If you heard nothing, Windows is muting it or ` +
        "sending it to another device: open Windows Settings → System → Sound → Volume mixer and check the entry " +
        "for Stream Treadmill (it can also appear as “Microsoft Edge WebView2”).",
    });
  };
  const [copied, setCopied] = useState("");
  const link = (a: Action) => `${config.triggerUrl}${encodeURIComponent(a.id)}?key=${config.triggerKey}`;
  const copyLink = (a: Action) =>
    run(async () => {
      await navigator.clipboard.writeText(link(a));
      setCopied(a.id);
      setTimeout(() => setCopied(""), 1500);
    });
  const createReward = (a: Action, platform: "twitch" | "kick") =>
    run(async () => setConfig(await api<Config>("POST", `/api/actions/${a.id}/reward`, { platform })));

  return (
    <>
      <p className="hint">
        Each action is triggered by a channel reward with the same name. Use “Create reward” so the app owns the reward.
        It then shows the reward to viewers only while it would work (hidden when viewer control is off, the action is
        disabled, or the treadmill is already at that limit), sets the cooldown on Twitch, and refunds anything it has
        to refuse. Twitch only displays cooldowns of 60 seconds or more. On Twitch an action can also be set off by
        bits, gifted subs, a subscription, an incoming raid, or a hype train reaching a level (once per train; make
        one action per level to have it build up); those follow the same safety rules but cannot be refunded when refused.
        With a UREVO treadmill connected in UREVO mode (Devices tab), an action can change the treadmill’s lights
        instead of the belt; with “Undo after” set, the lights go back to your own setting afterwards.
      </p>
      {draft.map((a) => {
        const isSpeed = a.type.startsWith("speed");
        const isLight = a.type === "light";
        const status = state.actions[a.id];
        return (
          <Card
            key={a.id}
            title={a.name || "Untitled"}
            aside={
              <label className="check">
                <input type="checkbox" checked={a.enabled} onChange={(e) => patch(a.id, { enabled: e.target.checked })} />
                Enabled
              </label>
            }
          >
            <p className="status">
              <StatusDot status={status?.available ? "connected" : "disconnected"} />
              {status?.available
                ? "Offered to viewers"
                : `Hidden from viewers: ${status?.reason ?? "save your actions first"}`}
            </p>
            <div className="row">
              <label className="field grow">
                Reward name
                <input type="text" maxLength={45} value={a.name} onChange={(e) => patch(a.id, { name: e.target.value })} />
              </label>
              <label className="field">
                Cost (points)
                <Num value={a.cost} min={1} onChange={(v) => patch(a.id, { cost: Math.round(v) })} />
              </label>
            </div>
            <div className="row">
              <label className="field">
                Effect
                <select
                  value={a.type}
                  onChange={(e) => {
                    const type = e.target.value as ActionType;
                    // A light action needs a light setting to start from.
                    const light = type === "light" && !a.light?.effect ? { effect: 1, color: "#ff0000" } : a.light;
                    patch(a.id, { type, light });
                  }}
                >
                  {Object.entries(typeLabels).map(([k, v]) => (
                    <option key={k} value={k}>
                      {v}
                    </option>
                  ))}
                </select>
              </label>
              {isLight ? (
                <LightPicker value={a.light} onChange={(light) => patch(a.id, { light })} />
              ) : (
                <label className="field">
                  {isSpeed ? speedUnit(u) : "%"}
                  <Num
                    step={isSpeed ? 0.1 : 0.5}
                    value={isSpeed ? toUserSpeed(a.value, u) : a.value}
                    onChange={(v) => patch(a.id, { value: isSpeed ? fromUserSpeed(v, u) : v })}
                  />
                </label>
              )}
              <label className="field">
                Undo after (s, 0 = never)
                <Num value={a.durationSec} min={0} onChange={(v) => patch(a.id, { durationSec: Math.round(v) })} />
              </label>
              <label className="field">
                Cooldown (s)
                <Num value={a.cooldownSec} min={0} onChange={(v) => patch(a.id, { cooldownSec: Math.round(v) })} />
              </label>
            </div>
            <div className="row">
              <span className="row-label">Twitch also</span>
              <label className="field">
                Bits, at least (0 = off)
                <Num value={a.bitsMin} min={0} onChange={(v) => patch(a.id, { bitsMin: Math.max(0, Math.round(v)) })} />
              </label>
              <label className="field">
                Gifted subs, at least (0 = off)
                <Num value={a.giftMin} min={0} onChange={(v) => patch(a.id, { giftMin: Math.max(0, Math.round(v)) })} />
              </label>
              <label className="field">
                Raid, viewers at least (0 = off)
                <Num value={a.raidMin} min={0} onChange={(v) => patch(a.id, { raidMin: Math.max(0, Math.round(v)) })} />
              </label>
              <label className="field">
                Hype train level (0 = off)
                <Num value={a.hypeLevel} min={0} onChange={(v) => patch(a.id, { hypeLevel: Math.max(0, Math.round(v)) })} />
              </label>
              <label className="check">
                <input type="checkbox" checked={a.onSub} onChange={(e) => patch(a.id, { onSub: e.target.checked })} />
                On a subscription
              </label>
            </div>
            <div className="row">
              <label className="field">
                Sound
                <select value={a.sound} onChange={(e) => patch(a.id, { sound: e.target.value })}>
                  <option value="">The overlay’s alert sound</option>
                  {alertSounds.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.label}
                    </option>
                  ))}
                  {sounds.map((name) => (
                    <option key={name} value={soundFile + name}>
                      File: {name}
                    </option>
                  ))}
                  {a.sound.startsWith(soundFile) && !sounds.includes(a.sound.slice(soundFile.length)) && (
                    <option value={a.sound}>Missing file: {a.sound.slice(soundFile.length)}</option>
                  )}
                </select>
              </label>
              <button disabled={a.sound === "off"} onClick={() => preview(a)}>
                Play sound
              </button>
              <button
                onClick={() => {
                  uploadFor.current = a.id;
                  picker.current?.click();
                }}
              >
                Add a sound file…
              </button>
            </div>
            {heard.at === a.id && <p className="hint">{heard.text}</p>}
            <div className="row">
              <button disabled={dirty} onClick={() => run(() => api("POST", `/api/actions/${a.id}/test`))}>
                Test now
              </button>
              <button
                disabled={dirty || state.twitch.state !== "connected" || !!a.twitchRewardId}
                onClick={() => createReward(a, "twitch")}
              >
                {a.twitchRewardId ? "Twitch reward created" : "Create Twitch reward"}
              </button>
              <button
                disabled={dirty || state.kick.state !== "connected" || !!a.kickRewardId}
                onClick={() => createReward(a, "kick")}
              >
                {a.kickRewardId ? "Kick reward created" : "Create Kick reward"}
              </button>
              <button disabled={dirty} title={link(a)} onClick={() => copyLink(a)}>
                {copied === a.id ? "Copied" : "Copy trigger link"}
              </button>
              <span className="grow" />
              <button className="danger" onClick={() => setDraft(draft.filter((x) => x.id !== a.id))}>
                Remove
              </button>
            </div>
          </Card>
        );
      })}
      <input
        ref={picker}
        type="file"
        accept=".mp3,.wav,.ogg,audio/mpeg,audio/wav,audio/ogg"
        hidden
        onChange={(e) => {
          const file = e.target.files?.[0];
          e.target.value = "";
          if (file) void upload(file);
        }}
      />
      <Card title="Sound files">
        <p className="hint">
          Each action can play its own sound when it runs: one of the built-in sounds, or an .mp3, .wav or .ogg file
          of your own (up to 5 MB). The sound plays in OBS through the overlay’s browser source, at the volume set
          on the Overlay tab, and in this app too when “Play a sound in this app” is ticked in Settings. Only use
          audio you have the right to play on stream.
        </p>
        {heard.at === "files" && <p className="hint">{heard.text}</p>}
        {sounds.length === 0 ? (
          <p className="muted">No sound files yet.</p>
        ) : (
          sounds.map((name) => (
            <div className="row" key={name}>
              <span className="grow">{name}</span>
              <button onClick={() => run(() => playSound(soundFile + name, "off", config.overlay.alertVolume || 0.6, true).then(() => verify(soundFile + name, "files")))}>
                Play
              </button>
              <button
                className="danger"
                onClick={() => {
                  if (window.confirm(`Remove ${name}? Actions that use it go back to the overlay’s alert sound.`)) {
                    void removeSound(name);
                  }
                }}
              >
                Remove
              </button>
            </div>
          ))
        )}
        <div className="row">
          <button
            onClick={() => {
              uploadFor.current = "";
              picker.current?.click();
            }}
          >
            Add a sound file…
          </button>
        </div>
      </Card>
      <Card title="Trigger links for other tools">
        <p className="hint">
          Every action has a link that runs it when another program on this PC fetches it: Streamer.bot (“Fetch
          URL”), Mix It Up (“Web request”), SAMMI, or a Stream Deck “Website” key with “GET request in background”
          ticked. Use “Copy trigger link” on the action. Add <code>&amp;user=Name</code> to say who set it off; that
          name appears in the alert, the activity log and the leaderboard. A link follows the same rules as a viewer
          reward: viewer control must be on, cooldowns and safety limits apply, and it can never start the belt. The
          link only works from this PC and contains a secret key; if it gets out, make a new key and the old links
          stop working.
        </p>
        <div className="row">
          <button
            onClick={() => {
              if (window.confirm("Make a new key? Every trigger link you have copied so far will stop working.")) {
                run(async () => setConfig(await api<Config>("POST", "/api/trigger-key")));
              }
            }}
          >
            Make a new key
          </button>
        </div>
      </Card>
      <div className="row sticky">
        <button onClick={add}>Add action</button>
        <span className="grow" />
        {dirty && <span className="muted">Unsaved changes</span>}
        <button disabled={!dirty} onClick={() => setDraft(config.actions)}>
          Discard
        </button>
        <button className="primary" disabled={!dirty} onClick={save}>
          Save actions
        </button>
      </div>
    </>
  );
}
