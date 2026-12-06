// Draws key faces as SVG, so every key shows live information and looks the
// same regardless of the title font the user has chosen in Stream Deck.

export interface Face {
  /** Small caption at the top, e.g. "SPEED". */
  label: string;
  /** Large text in the middle, e.g. "2.5" or a symbol. */
  value: string;
  /** Small text at the bottom, e.g. "mph" or "+0.1 mph". */
  detail?: string;
  /** Accent colour for the value. */
  color?: string;
  /** Dimmed keys are ones that would do nothing right now. */
  dim?: boolean;
}

export const colors = {
  text: "#e8ecf3",
  muted: "#94a0b4",
  accent: "#9478ff",
  good: "#3ecf8e",
  bad: "#ff6b6b",
  warn: "#f5b942",
};

const escapeXml = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");

export function renderFace(f: Face): string {
  const opacity = f.dim ? 0.35 : 1;
  // Shrink long values so they stay inside the key.
  const size = f.value.length <= 3 ? 58 : f.value.length <= 5 ? 44 : 32;
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="144" height="144" viewBox="0 0 144 144">
<rect width="144" height="144" fill="#12151c"/>
<g opacity="${opacity}" font-family="Segoe UI, Helvetica, Arial, sans-serif" text-anchor="middle">
<text x="72" y="30" font-size="20" font-weight="600" fill="${colors.muted}">${escapeXml(f.label.toUpperCase())}</text>
<text x="72" y="${72 + size * 0.36}" font-size="${size}" font-weight="700" fill="${f.color ?? colors.text}">${escapeXml(f.value)}</text>
<text x="72" y="130" font-size="20" font-weight="600" fill="${colors.muted}">${escapeXml(f.detail ?? "")}</text>
</g>
</svg>`;
  return `data:image/svg+xml,${encodeURIComponent(svg)}`;
}
