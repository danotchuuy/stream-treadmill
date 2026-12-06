import { useCallback, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { api, Config, useLiveState } from "../api";
import { ActionsTab } from "./ActionsTab";
import { Dashboard } from "./Dashboard";
import { DevicesTab } from "./DevicesTab";
import { PlatformsTab } from "./PlatformsTab";
import { SettingsTab } from "./SettingsTab";
import "./panel.css";

const tabs = ["Dashboard", "Devices", "Actions", "Platforms", "Settings"] as const;
type Tab = (typeof tabs)[number];

/** Runs a request and reports failure in the banner; resolves true on success. */
export type Run = (fn: () => Promise<unknown>) => Promise<boolean>;

function App() {
  const { state, online } = useLiveState();
  const [config, setConfig] = useState<Config | null>(null);
  const [tab, setTab] = useState<Tab>("Dashboard");
  const [error, setError] = useState("");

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

  useEffect(() => {
    run(async () => setConfig(await api<Config>("GET", "/api/config")));
  }, [run]);

  if (!state || !config) {
    return <div className="loading">{error || "Starting…"}</div>;
  }
  const props = { state, config, setConfig, run };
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
        {tab === "Platforms" && <PlatformsTab {...props} />}
        {tab === "Settings" && <SettingsTab {...props} />}
      </main>
    </div>
  );
}

createRoot(document.getElementById("root")!).render(<App />);
