import { useCallback, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { api, Config, openExternal, UpdateStatus, useLiveState, useUpdateStatus } from "../api";
import { ActionsTab } from "./ActionsTab";
import { Dashboard } from "./Dashboard";
import { DevicesTab } from "./DevicesTab";
import { HistoryTab } from "./HistoryTab";
import { OverlayTab } from "./OverlayTab";
import { PlatformsTab } from "./PlatformsTab";
import { ProgramsTab } from "./ProgramsTab";
import { useAlertSound } from "../sound";
import { SettingsTab } from "./SettingsTab";
import "./panel.css";

const tabs = ["Dashboard", "Devices", "Actions", "Programs", "Platforms", "Overlay", "History", "Settings"] as const;
type Tab = (typeof tabs)[number];

/** Runs a request and reports failure in the banner; resolves true on success. */
export type Run = (fn: () => Promise<unknown>) => Promise<boolean>;

function App() {
  const { state, online } = useLiveState();
  const [config, setConfig] = useState<Config | null>(null);
  const [tab, setTab] = useState<Tab>("Dashboard");
  const [error, setError] = useState("");
  const [update, setUpdate] = useUpdateStatus();

  const run: Run = useCallback(async (fn) => {
    try {
      await fn();
      setError("");
      return true;
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      return false;
    }
  }, []);

  // Loaded at start, and again when something other than this window
  // (an AI assistant) changed the settings.
  const configRev = state?.configRev ?? 0;
  useEffect(() => {
    run(async () => setConfig(await api<Config>("GET", "/api/config")));
  }, [run, configRev]);

  // The alert sound for the person on the treadmill; the overlay has its own.
  const chosen = config?.overlay.alertSound ?? "off";
  useAlertSound(
    state?.alerts ?? [],
    !!config?.appSound,
    chosen === "off" ? "chime" : chosen,
    config?.overlay.alertVolume ?? 0.6,
  );

  if (!state || !config) {
    return <div className="loading">{error || "Starting…"}</div>;
  }
  const props = { state, config, setConfig, run, update, setUpdate };
  const installing = update?.state === "downloading" || update?.state === "restarting";
  return (
    <div className="app">
      <header>
        <h1>Stream Treadmill</h1>
        <nav>
          {tabs.map((t) => (
            <button key={t} className={t === tab ? "tab active" : "tab"} onClick={() => setTab(t)}>
              {t}
            </button>
          ))}
        </nav>
        <label
          className={state.overlayHidden ? "arm" : "arm on"}
          title="Show or hide the overlay on your stream. Sounds keep playing while it is hidden."
        >
          <input
            type="checkbox"
            checked={!state.overlayHidden}
            onChange={(e) => run(() => api("POST", "/api/overlay/hidden", { hidden: !e.target.checked }))}
          />
          Overlay {state.overlayHidden ? "hidden" : "shown"}
        </label>
        <label className={state.viewerControl ? "arm on" : "arm"} title="Allow viewers to control the treadmill">
          <input
            type="checkbox"
            checked={state.viewerControl}
            onChange={(e) => run(() => api("POST", "/api/viewer-control", { enabled: e.target.checked }))}
          />
          Viewer control {state.viewerControl ? "ON" : "off"}
        </label>
      </header>
      {!online && <div className="banner">Lost connection to the app. Reconnecting…</div>}
      {state.testMode && (
        <div className="banner test">
          Test mode is on: what you walk is not added to your lifetime distance, records or streaks.
          <button onClick={() => run(() => api("POST", "/api/test-mode", { enabled: false }))}>Turn off test mode</button>
        </div>
      )}
      {update?.available && (
        <div className="banner info">
          {update.state === "downloading" && `Downloading ${update.latest}… ${Math.round(update.progress * 100)}%`}
          {update.state === "restarting" && `Restarting into ${update.latest}…`}
          {!installing && (
            <>
              Version {update.latest} is available (you have {update.current}).
              {update.canInstall && (
                <button
                  className="primary"
                  onClick={() => run(async () => setUpdate(await api<UpdateStatus>("POST", "/api/update/install")))}
                >
                  Install and restart
                </button>
              )}
              <button onClick={() => openExternal(update.pageUrl)}>What’s new</button>
            </>
          )}
        </div>
      )}
      {error && (
        <div className="banner" role="alert">
          {error}
          <button className="link" onClick={() => setError("")}>
            Dismiss
          </button>
        </div>
      )}
      <main>
        {tab === "Dashboard" && <Dashboard {...props} />}
        {tab === "Devices" && <DevicesTab {...props} />}
        {tab === "Actions" && <ActionsTab {...props} />}
        {tab === "Programs" && <ProgramsTab {...props} />}
        {tab === "Platforms" && <PlatformsTab {...props} />}
        {tab === "Overlay" && <OverlayTab {...props} />}
        {tab === "History" && <HistoryTab {...props} />}
        {tab === "Settings" && <SettingsTab {...props} />}
      </main>
    </div>
  );
}

createRoot(document.getElementById("root")!).render(<App />);
