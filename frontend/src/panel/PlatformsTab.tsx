import { useState } from "react";
import { api, Config, openExternal, PlatformStatus } from "../api";
import { Card, StatusDot, TabProps } from "./shared";

function StatusLine({ name, s }: { name: string; s: PlatformStatus }) {
  const text: Record<PlatformStatus["state"], string> = {
    disconnected: "Not connected",
    authorizing: "Waiting for you to approve the sign-in…",
    connecting: "Connecting…",
    connected: `Connected as ${s.user}. Listening for ${name} redemptions.`,
    error: "Connection problem",
  };
  return (
    <>
      <p className="status">
        <StatusDot status={s.state} />
        {text[s.state]}
      </p>
      {s.error && <p className="bad-text">{s.error}</p>}
      {s.notice && <p className="warn-text">{s.notice}</p>}
    </>
  );
}

export function PlatformsTab({ state, config, setConfig, run }: TabProps) {
  const [twitchId, setTwitchId] = useState(config.twitch.clientId);
  const [kickId, setKickId] = useState(config.kick.clientId);
  const [kickSecret, setKickSecret] = useState("");
  const tw = state.twitch;
  const kk = state.kick;
  const signedIn = (s: PlatformStatus) => s.state === "connected" || s.state === "connecting" || (s.state === "error" && !!s.user);

  return (
    <>
      <Card title="Twitch">
        <StatusLine name="Twitch" s={tw} />
        {tw.state === "authorizing" && tw.userCode && (
          <div className="code-box">
            <div>
              Enter this code on Twitch: <strong className="code">{tw.userCode}</strong>
            </div>
            <button className="primary" onClick={() => openExternal(tw.verifyUrl ?? "https://www.twitch.tv/activate")}>
              Open Twitch
            </button>
          </div>
        )}
        {signedIn(tw) ? (
          <>
            <div className="row">
              <label className="check">
                <input
                  type="checkbox"
                  checked={config.chat.enabled}
                  onChange={(e) =>
                    run(async () =>
                      setConfig(await api<Config>("PUT", "/api/config", { ...config, chat: { enabled: e.target.checked } })),
                    )
                  }
                />
                Answer chat commands
              </label>
              <span className="grow" />
              <button onClick={() => run(() => api("POST", "/api/twitch/logout"))}>Disconnect Twitch</button>
            </div>
            <p className="hint">
              Commands: <code>{config.chatCommands.join(" ")}</code>.
              Replies are posted from your own account, at most once every ten seconds per command. Bits, gifted
              subs, subscriptions, raids and hype trains can set off actions too; choose which on the Actions tab.
            </p>
          </>
        ) : (
          <>
            <div className="row">
              <label className="field grow">
                Client ID
                <input type="text" value={twitchId} onChange={(e) => setTwitchId(e.target.value)} spellCheck={false} />
              </label>
              <button
                className="primary"
                disabled={!twitchId.trim()}
                onClick={() => run(() => api("POST", "/api/twitch/login", { clientId: twitchId }))}
              >
                Connect Twitch
              </button>
            </div>
            <p className="hint">
              Register an application at dev.twitch.tv/console/apps with client type <strong>Public</strong> and
              redirect URL <code>https://localhost</code>, then paste its Client ID here. Twitch insists on a redirect
              URL, but this app signs in with a code instead and never uses it. Channel points need Affiliate or
              Partner status.
            </p>
          </>
        )}
      </Card>

      <Card title="Kick">
        <StatusLine name="Kick" s={kk} />
        {signedIn(kk) ? (
          <button onClick={() => run(() => api("POST", "/api/kick/logout"))}>Disconnect Kick</button>
        ) : (
          <>
            <div className="row">
              <label className="field grow">
                Client ID
                <input type="text" value={kickId} onChange={(e) => setKickId(e.target.value)} spellCheck={false} />
              </label>
              <label className="field grow">
                Client Secret
                <input
                  type="password"
                  value={kickSecret}
                  placeholder={config.kick.hasSecret ? "Saved. Leave blank to keep it." : ""}
                  onChange={(e) => setKickSecret(e.target.value)}
                />
              </label>
              <button
                className="primary"
                disabled={!kickId.trim() || (!kickSecret.trim() && !config.kick.hasSecret)}
                onClick={() =>
                  run(async () => {
                    const { url } = await api<{ url: string }>("POST", "/api/kick/login", {
                      clientId: kickId,
                      clientSecret: kickSecret,
                    });
                    setKickSecret("");
                    openExternal(url);
                  })
                }
              >
                Connect Kick
              </button>
            </div>
            <p className="hint">
              Create an app in your Kick account settings (Developer tab) with this exact redirect URL:{" "}
              <code>{config.kick.redirectUri}</code>, and enable the “read user information” and channel rewards read and
              write scopes. Kick
              rewards must go to the request queue (not “skip queue”), because the app picks redemptions up from there.
            </p>
          </>
        )}
      </Card>
    </>
  );
}
