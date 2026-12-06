import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Two pages: the control panel (index.html) and the OBS overlay (overlay.html).
export default defineConfig({
  plugins: [react()],
  build: {
    rollupOptions: { input: { index: "index.html", overlay: "overlay.html" } },
  },
  server: {
    // `npm run dev` against a running backend (go run ./cmd/headless).
    proxy: { "/api": "http://127.0.0.1:47821", "/bootstrap.json": "http://127.0.0.1:47821" },
  },
});
