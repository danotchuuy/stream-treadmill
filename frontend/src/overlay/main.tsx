import { createRoot } from "react-dom/client";
import { OverlayOptions, useLiveState } from "../api";
import { OverlayView } from "./OverlayView";
import "./page.css";

function Overlay() {
  const { state } = useLiveState();
  if (!state) return null;
  // ?layout=row or ?layout=column overrides the saved layout for one source.
  const layout = new URLSearchParams(location.search).get("layout");
  const options: OverlayOptions =
    layout === "row" || layout === "column" ? { ...state.overlay, layout } : state.overlay;
  return <OverlayView state={state} options={options} sound hidden={state.overlayHidden} />;
}

createRoot(document.getElementById("root")!).render(<Overlay />);
