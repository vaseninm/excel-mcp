// Vite scaffold adapted from BuWH/open-excel vite.config.ts at
// 5bd3d3e4d3fd62bd997992b2e0a4003ecfb595eb; see ../NOTICE.
// Provider proxies and automatic certificate/trust changes are intentionally absent.
import { fileURLToPath, URL } from "node:url";
import { defineConfig } from "vite";

export default defineConfig({
  root: fileURLToPath(new URL(".", import.meta.url)),
  base: "./",
  server: {
    host: "127.0.0.1",
    port: 5173,
    strictPort: true,
  },
  preview: {
    host: "127.0.0.1",
    port: 4173,
    strictPort: true,
  },
  build: {
    outDir: "dist",
    target: "es2022",
    rollupOptions: {
      input: fileURLToPath(new URL("taskpane.html", import.meta.url)),
    },
  },
});
