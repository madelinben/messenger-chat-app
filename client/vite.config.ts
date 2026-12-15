import { defineConfig } from "vite";

// In development the page runs on :5173 and talks to the Go server on :8080 through this proxy,
// so cookies and the WebSocket work as if they were on one site.
export default defineConfig({
  server: { proxy: { "/api": "http://localhost:8080", "/ws": { target: "ws://localhost:8080", ws: true } } },
  build: { outDir: "dist" },
});
