import { defineConfig } from "vite-plus";
import react from "@vitejs/plugin-react";

const service = "http://127.0.0.1:4318";

export default defineConfig({
  plugins: [react()],
  server: {
    port: 4317,
    strictPort: true,
    // Changes inside browser profiles and test reports must not reload the UI.
    watch: { ignored: ["**/.data/**", "**/test-results/**", "**/playwright-report/**"] },
    proxy: {
      "/api": {
        target: service,
        changeOrigin: true,
        ws: true,
        // The API uses Host to build direct CDP URLs. Translate only the local UI's
        // own origin, leaving originless clients alone and rejecting foreign origins.
        bypass(req) {
          if (req.headers.origin === undefined) return;
          if (
            req.headers.host !== "127.0.0.1:4317" ||
            req.headers.origin !== "http://127.0.0.1:4317"
          )
            return false;
          req.headers.origin = service;
        },
      },
      "/lab": service,
    },
  },
});
