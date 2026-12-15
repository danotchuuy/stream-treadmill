import { useState } from "react";
import { api, DeviceState } from "../api";
import { Card, StatusDot, TabProps } from "./shared";

function DeviceCard(props: TabProps & { kind: "treadmill" | "hrm"; title: string; device: DeviceState; help: string }) {
  const { state, run, kind, device } = props;
  const scan = state.scan;
  const mine = scan.kind === kind;
  // Devices advertising the right service first, then strongest signal.
  const all = mine ? [...scan.devices].sort((a, b) => Number(b.match) - Number(a.match) || b.rssi - a.rssi) : [];
  // Devices with no name and no matching service are hidden until asked for.
  const [showAll, setShowAll] = useState(false);
  const hidden = all.filter((d) => !d.name && !d.match).length;
  const found = showAll ? all : all.filter((d) => d.name || d.match);

  return (
    <Card title={props.title}>
      <p className="status">
        <StatusDot status={device.status} />
        {device.status === "connected" && `Connected to ${device.name}`}
        {device.status === "connecting" &&
          (device.retry > 0
            ? `Connection lost. Reconnecting to ${device.name} (attempt ${device.retry})…`
            : `Connecting to ${device.name}…`)}
        {device.status === "disconnected" &&
          (device.retry > 0 ? `Connection lost. Trying again shortly (attempt ${device.retry})` : "Not connected")}
      </p>
      {device.error && <p className="bad-text">{device.error}</p>}
      <div className="row">
        {device.status === "disconnected" ? (
          <>
            {device.remembered && (
              <button className="primary" onClick={() => run(() => api("POST", "/api/devices/reconnect", { kind }))}>
                Reconnect to {device.remembered}
              </button>
            )}
            <button
              className={device.remembered ? undefined : "primary"}
              disabled={scan.running}
              onClick={() => run(() => api("POST", "/api/devices/scan", { kind }))}
            >
              {scan.running && mine ? "Scanning…" : "Scan for devices"}
            </button>
            {kind === "treadmill" && (
              <button onClick={() => run(() => api("POST", "/api/devices/connect", { kind: "simulator" }))}>
                Use simulated treadmill
              </button>
            )}
            {device.retry > 0 && (
              <button onClick={() => run(() => api("POST", "/api/devices/disconnect", { kind }))}>Stop trying</button>
            )}
            {device.remembered && (
              <button className="link" onClick={() => run(() => api("POST", "/api/devices/forget", { kind }))}>
                Forget {device.remembered}
              </button>
            )}
          </>
        ) : (
          <button onClick={() => run(() => api("POST", "/api/devices/disconnect", { kind }))}>Disconnect</button>
        )}
      </div>
      {device.status === "disconnected" && mine && (
        <>
          {scan.error && <p className="bad-text">{scan.error}</p>}
          {found.length > 0 && (
            <ul className="devices">
              {found.map((d) => (
                <li key={d.address}>
                  <span>
                    <strong>{d.name || "Unnamed device"}</strong>
                    <span className="muted"> {d.address}</span>
                    {d.match && <span className="tag">compatible</span>}
                  </span>
                  <button
                    onClick={() =>
                      run(() => api("POST", "/api/devices/connect", { kind, address: d.address, name: d.name || d.address }))
                    }
                  >
                    Connect
                  </button>
                </li>
              ))}
            </ul>
          )}
          {hidden > 0 && (
            <label className="check">
              <input type="checkbox" checked={showAll} onChange={(e) => setShowAll(e.target.checked)} />
              Show {hidden} unnamed device{hidden === 1 ? "" : "s"}
            </label>
          )}
          {!scan.running && !scan.error && all.length === 0 && (
            <p className="hint">
              No Bluetooth devices were seen at all. Check that Bluetooth is turned on in Windows and that this PC has a
              Bluetooth LE adapter.
            </p>
          )}
          {!scan.running && !scan.error && all.length > 0 && !all.some((d) => d.match) && (
            <p className="hint">
              Saw {all.length} Bluetooth device{all.length === 1 ? "" : "s"}, but none is advertising as a compatible
              device. {props.help}
            </p>
          )}
        </>
      )}
    </Card>
  );
}

export function DevicesTab(props: TabProps) {
  return (
    <>
      <DeviceCard
        {...props}
        kind="treadmill"
        title="Treadmill"
        device={props.state.treadmill}
        help="Make sure the treadmill is on, supports Bluetooth FTMS, and is not connected to another app or phone."
      />
      <DeviceCard
        {...props}
        kind="hrm"
        title="Heart rate monitor (optional)"
        device={props.state.hrm}
        help="Put the strap or watch into broadcast mode and make sure no other app is connected to it. Phone apps that relay a watch must be open on screen while you scan and connect."
      />
      <label className="check">
        <input
          type="checkbox"
          checked={props.state.urevoMode}
          onChange={(e) => props.run(() => api("POST", "/api/devices/urevo", { enabled: e.target.checked }))}
        />
        UREVO mode: connect with UREVO’s own protocol (adds the light strip and beeper)
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={props.state.autoReconnect}
          onChange={(e) => props.run(() => api("POST", "/api/devices/auto-reconnect", { enabled: e.target.checked }))}
        />
        Reconnect to the remembered devices when the app starts
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={props.state.retryOnDrop}
          onChange={(e) => props.run(() => api("POST", "/api/devices/retry", { enabled: e.target.checked }))}
        />
        Reconnect by itself when a connection drops
      </label>
      <p className="hint">
        The app remembers the last treadmill and heart rate monitor it connected to. Reconnecting looks for the device
        by name, so it still works after a phone has changed its Bluetooth address; the device has to be on and
        broadcasting. Connecting never moves the belt. After a dropped
        connection the app keeps trying for about twenty minutes, a little less often each time; viewer rewards stay
        hidden until the treadmill is back.
      </p>
      <p className="hint">
        UREVO mode is for UREVO treadmills and was worked out on a URTM064. It applies from the next time the treadmill
        connects, so disconnect and reconnect after changing it. With it on, the Dashboard gains light controls and
        actions can change the lights; speed, incline, start, pause and stop work as before, and stopping takes a
        few seconds because the belt is paused first. The treadmill does not report distance finely in this mode, so
        the app works it out from the speed. If connecting fails with it on, turn it off: the standard connection
        works with any FTMS treadmill.
      </p>
      <p className="hint">
        Without a separate monitor, heart rate comes from the treadmill when it reports one (hand grips or a paired strap).
      </p>
    </>
  );
}
