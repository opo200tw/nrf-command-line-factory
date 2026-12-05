import { test, expect, Page } from "@playwright/test";
import { ChildProcess, spawn } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { AppState, firmwareFile } from "./helpers";

const BINARY = path.join(__dirname, ".bin", "nrf-factory");

const NO_JLINK = "燒錄失敗：找不到 J-Link";
const SETTLE_NOTICE = "找不到 J-Link，等待重新列舉…";
const SEVERAL_JLINKS = "燒錄失敗：找到多個 J-Link，請只保留一個：FAKE-JLINK-000A, FAKE-JLINK-000B";

const ZERO_LIST = `{"type":"info","data":{"devices":[]}}\n`;
const TWO_LIST =
  `{"type":"info","data":{"devices":[{"serialNumber":"FAKE-JLINK-000B","traits":{"jlink":true}},` +
  `{"serialNumber":"FAKE-JLINK-000A","traits":{"jlink":true}}]}}\n`;

// Answers preflight and `device list` only; any other call (program, erase,
// reset, ...) is recorded in refused and fails. The J-Link version lines keep
// preflight from falling back to launching an installed JLinkExe.
const FAKE_NRFUTIL = `#!/bin/sh
echo "$*" >> "$FAKE_DIR/calls"
case "$1 $2" in
  "--version "*) echo "nrfutil 0.0.0-fake" ;;
  "device --version")
    if [ "$3" = "--json" ]; then
      echo '{"type":"info","data":{"dependencies":[{"name":"JlinkARM","version":"V9.99"}]}}'
    else
      echo "nrfutil-device 0.0.0-fake"
      echo "Detected SEGGER J-Link version: V9.99"
    fi
    ;;
  "device list") cat "$FAKE_DIR/jlinks" ;;
  *) echo "$*" >> "$FAKE_DIR/refused"; echo "fake nrfutil: refused $*" >&2; exit 3 ;;
esac
`;

const ALLOWED_CALL = /^(--version|device --version|device --version --json|device list --traits jlink --json)$/;
const LIST_CALL = "device list --traits jlink --json";

type Instance = {
  process: ChildProcess;
  url: string;
  base: string;
  token: string;
  root: string;
  fakeDir: string;
  console: string[];
};

function startInstance(): { instance: Instance; ready: Promise<void> } {
  const root = mkdtempSync(path.join(tmpdir(), "nrf-factory-jlink-count-"));
  const fakeDir = path.join(root, "fake");
  const tempDir = path.join(root, "tmp");
  const projectsDir = path.join(root, "projects");
  const configDir = path.join(root, "config");
  for (const dir of [fakeDir, tempDir, projectsDir]) mkdirSync(dir);
  const script = path.join(fakeDir, "nrfutil");
  writeFileSync(script, FAKE_NRFUTIL, { mode: 0o755 });
  writeFileSync(path.join(fakeDir, "jlinks"), ZERO_LIST);

  const child = spawn(BINARY, ["-dev", "-no-browser", "-addr", "127.0.0.1:0", "-projects", projectsDir], {
    cwd: root,
    env: {
      ...process.env,
      NRFUTIL_PATH: script,
      NRFUTIL_HOME: path.join(root, "nrfutil-home"),
      FAKE_DIR: fakeDir,
      TMPDIR: tempDir,
      NRF_FACTORY_STATE_DIR: path.join(root, "state"),
      NRF_FACTORY_CONFIG_DIR: configDir,
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  const instance: Instance = { process: child, url: "", base: "", token: "", root, fakeDir, console: [] };

  const ready = new Promise<void>((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error(`no URL within 20s:\n${instance.console.join("")}`)), 20_000);
    let pending = "";
    child.stdout!.setEncoding("utf8").on("data", (chunk: string) => {
      instance.console.push(chunk);
      pending += chunk;
      const lines = pending.split("\n");
      pending = lines.pop()!;
      for (const line of lines) {
        if (line.startsWith("nRF Factory: ")) {
          instance.url = line.slice("nRF Factory: ".length).trim();
          const parsed = new URL(instance.url);
          instance.base = parsed.origin;
          instance.token = new URLSearchParams(parsed.hash.slice(1)).get("token") ?? "";
          clearTimeout(timer);
          resolve();
        }
      }
    });
    child.stderr!.setEncoding("utf8").on("data", (chunk: string) => instance.console.push(chunk));
    child.on("error", (error) => {
      clearTimeout(timer);
      reject(error);
    });
    child.on("exit", (code, signal) => {
      clearTimeout(timer);
      reject(new Error(`exited early (code ${code}, signal ${signal}):\n${instance.console.join("")}`));
    });
  });
  return { instance, ready };
}

async function stopInstance(instance: Instance) {
  const child = instance.process;
  if (child.exitCode === null && child.signalCode === null) {
    const exited = new Promise<void>((resolve) => child.once("exit", () => resolve()));
    child.kill("SIGTERM");
    // SIGTERM waits for a running flash; do not let a stuck one outlive the test.
    const timer = setTimeout(() => child.kill("SIGKILL"), 5_000);
    await exited;
    clearTimeout(timer);
  }
  rmSync(instance.root, { recursive: true, force: true });
}

function readFake(instance: Instance, name: string): string | null {
  const file = path.join(instance.fakeDir, name);
  return existsSync(file) ? readFileSync(file, "utf8") : null;
}

async function flashL(page: Page, instance: Instance) {
  await page.goto(instance.url);
  await expect(page.locator("#resetButton")).toBeEnabled();
  await page.locator('.station[data-side="L"]').click();
  await page.setInputFiles("#firmware", firmwareFile("LEFT.hex"));
  await expect(page.locator("#flashButton")).toBeEnabled();
  await expect(page.locator("#leftCount")).toHaveText("0");
  await expect(page.locator("#rightCount")).toHaveText("0");
  await page.locator("#flashButton").click();
}

async function expectSettledAfterError(page: Page, instance: Instance) {
  await expect(page.locator("#leftCount")).toHaveText("0");
  await expect(page.locator("#rightCount")).toHaveText("0");
  await expect(page.locator("body")).not.toHaveClass(/busy/);
  await expect(page.locator("#flashButton")).toBeEnabled();
  await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");
  await expect(page.locator("#firmware")).toBeEnabled();
  await expect(page.locator("#resetButton")).toBeEnabled();
  await expect(page.locator('.station[data-side="R"]')).toBeEnabled();

  const state = (await (
    await page.request.get(instance.base + "/api/state", { headers: { "X-NRF-Factory-Token": instance.token } })
  ).json()) as AppState;
  expect(state.busy).toBe(false);
  expect(state.leftCount).toBe(0);
  expect(state.rightCount).toBe(0);
}

function expectOnlyListedJLinks(instance: Instance, minLists: number) {
  expect(readFake(instance, "refused")).toBeNull();
  const calls = (readFake(instance, "calls") ?? "").split("\n").filter(Boolean);
  expect(calls.filter((call) => call === LIST_CALL).length).toBeGreaterThanOrEqual(minLists);
  expect(calls.filter((call) => !ALLOWED_CALL.test(call))).toEqual([]);
}

test.describe("real backend with a fake nrfutil: J-Link count errors", () => {
  test.skip(process.platform === "win32", "the fake nrfutil is a POSIX shell script");
  // Both tests share one backend instance and its single busy lock.
  test.describe.configure({ mode: "default" });

  let instance: Instance;

  test.beforeAll(async () => {
    if (!existsSync(BINARY)) {
      throw new Error(`${BINARY} is missing; it is built by tests/global-setup.ts`);
    }
    const started = startInstance();
    instance = started.instance;
    await started.ready;
    if (!instance.token) throw new Error(`printed URL carries no #token=: ${instance.url}`);
    const response = await fetch(instance.base + "/api/state", { headers: { "X-NRF-Factory-Token": instance.token } });
    const state = (await response.json()) as AppState;
    if (state.command !== path.join(instance.fakeDir, "nrfutil")) {
      throw new Error(`backend is not using the fake nrfutil (command ${state.command}); refusing to flash`);
    }
  });

  test.afterAll(async () => {
    if (instance) await stopInstance(instance);
  });

  test.beforeEach(() => {
    rmSync(path.join(instance.fakeDir, "calls"), { force: true });
  });

  test("zero J-Links: the backend error reaches the trace in red and the page unlocks", async ({ page }) => {
    const pageErrors: Error[] = [];
    page.on("pageerror", (error) => pageErrors.push(error));
    writeFileSync(path.join(instance.fakeDir, "jlinks"), ZERO_LIST);

    await flashL(page, instance);

    const last = page.locator("#terminal .log-line").last();
    // The backend re-lists for jlinkSettleWait (6s) before giving up.
    await expect(last).toHaveText(NO_JLINK, { timeout: 15_000 });
    await expect(last).toHaveClass(/error/);
    await expect(page.locator(".log-line", { hasText: SETTLE_NOTICE })).toHaveCount(1);
    await expect(page.locator("#terminal")).toContainText("L 側：準備燒錄 LEFT.hex");
    await expectSettledAfterError(page, instance);
    expectOnlyListedJLinks(instance, 2);
    expect(pageErrors).toEqual([]);
  });

  test("several J-Links: the backend error with both serials reaches the trace in red", async ({ page }) => {
    const pageErrors: Error[] = [];
    page.on("pageerror", (error) => pageErrors.push(error));
    writeFileSync(path.join(instance.fakeDir, "jlinks"), TWO_LIST);

    await flashL(page, instance);

    const last = page.locator("#terminal .log-line").last();
    await expect(last).toHaveText(SEVERAL_JLINKS);
    await expect(last).toHaveClass(/error/);
    await expect(page.locator(".log-line", { hasText: SETTLE_NOTICE })).toHaveCount(0);
    await expect(page.locator("#terminal")).toContainText("L 側：準備燒錄 LEFT.hex");
    await expectSettledAfterError(page, instance);
    expectOnlyListedJLinks(instance, 1);
    expect(pageErrors).toEqual([]);
  });
});
