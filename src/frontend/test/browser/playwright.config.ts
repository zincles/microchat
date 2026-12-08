import { defineConfig, devices } from "@playwright/test";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../../", import.meta.url));
const port = process.env.MICROCHAT_BROWSER_TEST_PORT ?? "15478";
const baseURL = `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: ".",
  outputDir: "../../node_modules/.cache/microchat-browser",
  use: { baseURL, serviceWorkers: "block" },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"] } },
    { name: "touch", use: { ...devices["Pixel 7"], viewport: { width: 390, height: 844 } } },
  ],
  webServer: {
    command: "bash test/browser/serve.sh",
    cwd: root,
    env: { MICROCHAT_BROWSER_TEST_PORT: port },
    url: `${baseURL}/api/v1/health`,
    gracefulShutdown: { signal: "SIGTERM", timeout: 5000 },
  },
});
