import { defineConfig, devices } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

// The Go app serves the embedded web/index.html. tests/global-setup.ts runs it
// with -no-browser on a fixed loopback port and tests/global-teardown.ts stops
// it; most tests intercept /api/* so no nrfutil / J-Link hardware is required.
const HOST = "127.0.0.1";
const PORT = 17832;
const baseURL = `http://${HOST}:${PORT}`;
// Must match the state directory tests/global-setup.ts starts the server with.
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
  globalSetup: "./tests/global-setup.ts",
  globalTeardown: "./tests/global-teardown.ts",
});
