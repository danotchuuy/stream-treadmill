// Development check, not part of the plugin. It stands in for the Stream Deck
// software: launches the built plugin, shows three keys, presses some, and
// prints what the plugin sends back. Run the desktop app (or `go run
// ./cmd/headless`) with a treadmill connected first, then `npm run mock`.
import { spawn } from "node:child_process";
import { WebSocketServer } from "ws";

const U = "com.danotchuuy.stream-treadmill";
const wss = new WebSocketServer({ port: 28196 });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const seen = [];
let sock;
wss.on("connection", (ws) => {
  sock = ws;
  ws.on("message", (raw) => {
    const m = JSON.parse(raw);
    let note = m.event;
    if (m.event === "setFeedback") note += ` ${m.context}: ${JSON.stringify(m.payload)}`;
    if (m.event === "setImage") note += ` ${m.context}: ` + decodeURIComponent(m.payload.image).replace(/<[^>]+>/g, " ").replace(/\s+/g, " ").slice(20, 80);
    seen.push(note);
  });
});
const info = {
  application: { font: "", language: "en", platform: "windows", platformVersion: "10", version: "7.1.0" },
  plugin: { uuid: U, version: "0.1.0.0" },
  devicePixelRatio: 1,
  colors: {},
  devices: [{ id: "dev1", name: "Mock", size: { columns: 4, rows: 2 }, type: 7 }], // 7 = Stream Deck +
};
// Stream Deck runs a plugin from inside its .sdPlugin folder.
const plugin = spawn("node", ["bin/plugin.js", "-port", "28196", "-pluginUUID", "mock", "-registerEvent", "registerPlugin", "-info", JSON.stringify(info)], { stdio: "inherit", cwd: `${U}.sdPlugin` });
const appear = (id, context, column) => sock.send(JSON.stringify({
  action: `${U}.${id}`, event: "willAppear", context, device: "dev1",
  payload: { settings: {}, coordinates: { column, row: 0 }, controller: "Keypad", isInMultiAction: false, state: 0 },
}));
try {
  for (let i = 0; i < 40 && !sock; i++) await sleep(100);
  await sleep(300);
  appear("stat-speed", "k-speed", 0);
  appear("pause", "k-pause", 1);
  appear("speed-up", "k-up", 2);
  appear("start", "k-belt", 3);
  sock.send(JSON.stringify({ action: `${U}.speed-dial`, event: "willAppear", context: "d-speed", device: "dev1",
    payload: { settings: {}, coordinates: { column: 0, row: 0 }, controller: "Encoder", isInMultiAction: false } }));
  await sleep(500);
  sock.send(JSON.stringify({ action: `${U}.speed-dial`, event: "dialRotate", context: "d-speed", device: "dev1",
    payload: { settings: {}, coordinates: { column: 0, row: 0 }, controller: "Encoder", ticks: 3, pressed: false } }));
  await sleep(1500);
  for (const [id, context] of [["speed-up", "k-up"], ["start", "k-belt"], ["speed-up", "k-up"]]) {
    sock.send(JSON.stringify({ action: `${U}.${id}`, event: "keyDown", context, device: "dev1",
      payload: { settings: {}, coordinates: { column: 1, row: 0 }, isInMultiAction: false, state: 0 } }));
    await sleep(400);
  }
  await sleep(process.env.WAIT ? Number(process.env.WAIT) : 6000);
  console.log(seen.join("\n"));
} finally {
  plugin.kill();
  wss.close();
}
