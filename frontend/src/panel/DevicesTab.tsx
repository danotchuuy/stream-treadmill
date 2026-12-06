import { api, DeviceState } from "../api";
import { Card, StatusDot, TabProps } from "./shared";

function DeviceCard(props: TabProps & { kind: "treadmill" | "hrm"; title: string; device: DeviceState; help: string }) {
  const { state, run, kind, device } = props;
  const scan = state.scan;
  const mine = scan.kind === kind;
  // Devices advertising the right service first, then strongest signal.
  const found = mine ? [...scan.devices].sort((a, b) => Number(b.match) - Number(a.match) || b.rssi - a.rssi) : [];

  return (
    <Card title={props.title}>
      <p className="status">
        <StatusDot status={device.status} />
        {device.status === "connected" && `Connected to ${device.name}`}
        {device.status === "connecting" && `Connecting to ${device.name}…`}
        {device.status === "disconnected" && "Not connected"}
      </p>
      {device.error && <p className="bad-text">{device.error}</p>}
      <div className="row">
        {device.status === "disconnected" ? (
          <>
            <button
              className="primary"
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
          {!scan.running && !scan.error && found.length === 0 && <p className="hint">Nothing found. {props.help}</p>}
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
        help="Put the strap or watch into broadcast mode and make sure no other app is connected to it."
      />
      <p className="hint">
        Without a separate monitor, heart rate comes from the treadmill when it reports one (hand grips or a paired strap).
      </p>
    </>
  );
}
