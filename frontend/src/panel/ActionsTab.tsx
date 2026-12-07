import { useEffect, useState } from "react";
import { Action, ActionType, api, Config, fromUserSpeed, speedUnit, toUserSpeed } from "../api";
import { Card, Num, StatusDot, TabProps } from "./shared";

const typeLabels: Record<ActionType, string> = {
  speed_delta: "Change speed by",
  speed_set: "Set speed to",
  incline_delta: "Change incline by",
  incline_set: "Set incline to",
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
      },
    ]);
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
      </p>
      {draft.map((a) => {
        const isSpeed = a.type.startsWith("speed");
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
                <select value={a.type} onChange={(e) => patch(a.id, { type: e.target.value as ActionType })}>
                  {Object.entries(typeLabels).map(([k, v]) => (
                    <option key={k} value={k}>
                      {v}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field">
                {isSpeed ? speedUnit(u) : "%"}
                <Num
                  step={isSpeed ? 0.1 : 0.5}
                  value={isSpeed ? toUserSpeed(a.value, u) : a.value}
                  onChange={(v) => patch(a.id, { value: isSpeed ? fromUserSpeed(v, u) : v })}
                />
              </label>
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
              <span className="grow" />
              <button className="danger" onClick={() => setDraft(draft.filter((x) => x.id !== a.id))}>
                Remove
              </button>
            </div>
          </Card>
        );
      })}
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
