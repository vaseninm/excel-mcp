import { fileURLToPath } from "node:url";
import { defineConfig, type ResolvedConfig } from "vite";

const here = (path: string) => fileURLToPath(new URL(path, import.meta.url));

// Browser-only development pages. Excel itself is always served by the relay.
const loopbackOnly = (port: number) => ({ host: "127.0.0.1", port, strictPort: true });

const setupProbeFlag = "VITE_EXCEL_LIVE_MCP_INTEGRATION_SETUP_PROBE";

function setupProbeEnabled(config: ResolvedConfig): boolean {
  const defined = config.define?.[`import.meta.env.${setupProbeFlag}`];
  return defined === undefined ? config.env[setupProbeFlag] === "1" : defined === '"1"';
}

let keepFragmentForProbe = false;

export default defineConfig({
  root: here("."),
  // Relative URLs let one build work on whichever loopback port was installed.
  base: "./",
  plugins: [
    {
      name: "excel-bootstrap-isolation",
      configResolved(config) {
        keepFragmentForProbe = setupProbeEnabled(config);
      },
      // The page clears its URL fragment before Office.js loads. Only the setup
      // probe build reads the fragment itself, so only it drops that script.
      transformIndexHtml(html) {
        if (!keepFragmentForProbe) return html;
        return html.replace(/<script data-excel-bootstrap>[\s\S]*?<\/script>/, "");
      },
    },
  ],
  server: loopbackOnly(5173),
  preview: loopbackOnly(4173),
  build: {
    outDir: "dist",
    target: "es2022",
    rollupOptions: { input: here("taskpane.html") },
  },
});
