import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// The dev stack (go run ./cmd/devstack) listens on loopback only, so the
// proxy targets use the address and not the name "localhost".
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      "/api": "http://127.0.0.1:8080",
      "/idp": {
        target: "http://127.0.0.1:9000",
        rewrite: (path) => path.replace(/^\/idp/, ""),
      },
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["src/test/setup.ts"],
    // Vitest blanks every CSS import. The contrast test needs the real text
    // of tokens.css, so that one raw import is let through.
    css: { include: /tokens\.css\?raw$/ },
  },
});
