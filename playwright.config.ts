import { defineConfig, devices } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

// The Go app serves the embedded web/index.html. We run it with -no-browser on a
// fixed loopback port and let each test intercept /api/* so no nrfutil / J-Link
// hardware is required. -dev keeps the tool upload open for real-backend.spec.ts. `exec` replaces the build shell with the binary so
// Playwright's teardown kills the server process directly. NRF_FACTORY_CONFIG_DIR
// keeps the server off the developer's real station config.
const HOST = "127.0.0.1";
const PORT = 17832;
const baseURL = `http://${HOST}:${PORT}`;
const STATE_DIR = path.join(os.tmpdir(), "nrf-factory-playwright-state");

// A run interrupted mid-flash leaves an unconfirmed-flash marker that would add
// a notice to the next run. Workers load this file too, so only the runner,
// before it starts the server, clears it. Failing to clear only risks that
// extra notice, so it must not stop the config from loading.
if (!process.env.TEST_WORKER_INDEX) {
  try {
    fs.rmSync(path.join(STATE_DIR, "inflight"), { recursive: true, force: true });
  } catch {}
}

export default defineConfig({
  testDir: "./tests",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL,
    trace: "on-first-retry",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  webServer: {
    command: `go build -o tests/.bin/nrf-factory ./cmd/nrf-factory && exec tests/.bin/nrf-factory -dev -no-browser -addr ${HOST}:${PORT}`,
    url: baseURL,
    // Keeps the server's run logs out of the developer's real cache directory.
    env: {
      ...process.env,
      NRF_FACTORY_STATE_DIR: STATE_DIR,
      NRF_FACTORY_CONFIG_DIR: path.resolve("tests/.bin/config"),
    } as Record<string, string>,
    reuseExistingServer: !process.env.CI,
    timeout: 120_000,
    stdout: "pipe",
    stderr: "pipe",
  },
});
