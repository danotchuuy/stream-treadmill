import { ReactNode, useState } from "react";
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

/** A link that opens in the default browser rather than inside the app window. */
function Ext({ href, children }: { href: string; children: ReactNode }) {
  return (
    <a
      className="ext"
      href={href}
      onClick={(e) => {
        e.preventDefault();
        openExternal(href);
      }}
    >
      {children}
    </a>
  );
}

export function PlatformsTab({ state, config, setConfig, run }: TabProps) {
  const [twitchId, setTwitchId] = useState(config.twitch.clientId);
  const [kickId, setKickId] = useState(config.kick.clientId);
  const [kickSecret, setKickSecret] = useState("");
  const [stravaId, setStravaId] = useState(config.strava.clientId);
  const [stravaSecret, setStravaSecret] = useState("");
  const sv = state.strava;
  const save = (patch: Partial<Config>) =>
    run(async () => setConfig(await api<Config>("PUT", "/api/config", { ...config, ...patch })));
  const chatBox = (key: keyof Config["chat"], label: string) => (
    <label className="check">
      <input type="checkbox" checked={config.chat[key]} onChange={(e) => save({ chat: { ...config.chat, [key]: e.target.checked } })} />
      {label}
    </label>
  );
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
              {chatBox("enabled", "Answer chat commands")}
              {chatBox("announceActions", "Announce viewer actions in chat")}
              {chatBox("announceMilestones", "Announce milestones in chat")}
              <span className="grow" />
              <button onClick={() => run(() => api("POST", "/api/twitch/logout"))}>Disconnect Twitch</button>
            </div>
            <p className="hint">
              Commands: <code>{config.chatCommands.join(" ")}</code>.
              Replies are posted from your own account, at most once every ten seconds per command. Bits, gifted
              subs, subscriptions, raids and hype trains can set off actions too; choose which on the Actions tab.
              Announcements are posted the same way: one line when a viewer changes the treadmill (whichever platform
              or trigger link it came from), and one for each whole {config.units === "metric" ? "kilometre" : "mile"},
              the distance goal and a new longest session.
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
              Register an application at <Ext href="https://dev.twitch.tv/console/apps">dev.twitch.tv/console/apps</Ext> with client type <strong>Public</strong> and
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
              Create an app at <Ext href="https://kick.com/settings/developer">kick.com/settings/developer</Ext> (your Kick
              account settings, Developer tab) with this exact redirect URL:{" "}
              <code>{config.kick.redirectUri}</code>, and enable the “read user information” and channel rewards read and
              write scopes. Kick
              rewards must go to the request queue (not “skip queue”), because the app picks redemptions up from there.
            </p>
          </>
        )}
      </Card>

      <Card title="Strava">
        <p className="status">
          <StatusDot status={sv.state} />
          {sv.state === "connected"
            ? `Connected as ${sv.user}. Sessions can be uploaded from the History tab.`
            : sv.state === "authorizing"
              ? "Waiting for you to approve the app on Strava…"
              : sv.state === "error"
                ? "Connection problem"
                : "Not connected"}
        </p>
        {sv.error && <p className="bad-text">{sv.error}</p>}
        {sv.state === "connected" || (sv.state === "error" && !!sv.user) ? (
          <>
            <div className="row">
              <label className="check">
                <input
                  type="checkbox"
                  checked={config.strava.autoUpload}
                  onChange={(e) => save({ strava: { ...config.strava, autoUpload: e.target.checked } })}
                />
                Upload every finished session by itself
              </label>
              <label className="field">
                File activities as
                <select
                  value={config.strava.sportType}
                  onChange={(e) => save({ strava: { ...config.strava, sportType: e.target.value as "Walk" | "Run" } })}
                >
                  <option value="Walk">Walk</option>
                  <option value="Run">Run</option>
                </select>
              </label>
              <span className="grow" />
              <button onClick={() => run(() => api("POST", "/api/strava/logout"))}>Disconnect Strava</button>
            </div>
            <p className="hint">
              A session is finished when you press “Reset session” on the Dashboard or close the app. Automatic
              uploads cover sessions from now on, not older ones; a session that ended by closing the app goes up
              the next time the app starts. Simulated and test mode sessions are never uploaded by themselves.
            </p>
          </>
        ) : (
          <>
            <div className="row">
              <label className="field grow">
                Client ID
                <input type="text" value={stravaId} onChange={(e) => setStravaId(e.target.value)} spellCheck={false} />
              </label>
              <label className="field grow">
                Client Secret
                <input
                  type="password"
                  value={stravaSecret}
                  placeholder={config.strava.hasSecret ? "Saved. Leave blank to keep it." : ""}
                  onChange={(e) => setStravaSecret(e.target.value)}
                />
              </label>
              <button
                className="primary"
                disabled={!stravaId.trim() || (!stravaSecret.trim() && !config.strava.hasSecret)}
                onClick={() =>
                  run(async () => {
                    const { url } = await api<{ url: string }>("POST", "/api/strava/login", {
                      clientId: stravaId,
                      clientSecret: stravaSecret,
                    });
                    setStravaSecret("");
                    openExternal(url);
                  })
                }
              >
                Connect with Strava
              </button>
            </div>
            <p className="hint">
              Strava gives every member one API application of their own. Create yours at{" "}
              <Ext href="https://www.strava.com/settings/api">strava.com/settings/api</Ext>{" "}
              (any name and website will do) with <strong>Authorization Callback Domain</strong> set to{" "}
              <code>localhost</code>, then paste its Client ID and Client Secret here. The app only asks for
              permission to upload activities; it cannot read anything from your Strava account.
            </p>
          </>
        )}
      </Card>
    </>
  );
}
