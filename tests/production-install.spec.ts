import { test, expect } from "@playwright/test";
import { ChildProcess, spawn } from "node:child_process";
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { firmwareFile } from "./helpers";

const BINARY = path.join(__dirname, ".bin", "nrf-factory");
const CORE = "8.2.0";
const DEVICE = "2.19.4";
const CHECKING = "正在檢查 nRF Util…";
const INSTALLING = "正在安裝 nRF Util…";
const START = `安裝 nRF Util 開始：core ${CORE}、device ${DEVICE}（首次安裝）`;
const RESULT = "安裝 nRF Util 結果：完成";

// A shell stand-in for the bundled launcher: the first run unpacks the core
// named by NRFUTIL_BOOTSTRAP_TARBALL_PATH into NRFUTIL_HOME, and `install
// --tarball` waits for $FAKE_DIR/release so the page can be seen mid-install.
// Every call is logged with the NRFUTIL_HOME it ran under.
const FAKE_LAUNCHER = `#!/bin/sh
echo "$NRFUTIL_HOME|$*" >> "$FAKE_DIR/calls"
[ -n "$NRFUTIL_HOME" ] || exit 5
bin="$NRFUTIL_HOME/bin"
if [ ! -f "$bin/core" ]; then
  [ -n "$NRFUTIL_BOOTSTRAP_TARBALL_PATH" ] || exit 4
  mkdir -p "$bin" && head -n 1 "$NRFUTIL_BOOTSTRAP_TARBALL_PATH" > "$bin/core"
fi
case "$*" in
  "--version") echo "nrfutil $(cat "$bin/core") (fake)" ;;
  "device --version")
    [ -f "$bin/device" ] || { echo "Error: nrfutil command \\\`device\\\` not found."; exit 1; }
    echo "nrfutil-device $(cat "$bin/device") (fake)"
    ;;
  "device --version --json")
    echo '{"type":"info","data":{"dependencies":[{"name":"JlinkARM","version":"V9.99"}]}}'
    ;;
  "install --tarball "*)
    touch "$FAKE_DIR/started"
    while [ ! -f "$FAKE_DIR/release" ]; do [ -d "$FAKE_DIR" ] || exit 6; sleep 0.05; done
    head -n 1 "$3" > "$bin/device"
    ;;
  *) echo "$*" >> "$FAKE_DIR/refused"; exit 3 ;;
esac
`;

function targetTriple(): string {
  const arch = process.arch === "x64" ? "x86_64" : process.arch === "arm64" ? "aarch64" : process.arch;
  if (process.platform === "darwin") return `${arch}-apple-darwin`;
  return `${arch}-unknown-linux-gnu`;
}

type Instance = { child: ChildProcess; url: string; root: string; fakeDir: string; state: string; console: string[] };

async function startProduction(): Promise<Instance> {
  const root = mkdtempSync(path.join(tmpdir(), "nrf-factory-production-install-"));
  const dist = path.join(root, "dist");
  const third = path.join(dist, "3rd");
  const fakeDir = path.join(root, "fake");
  for (const dir of [third, fakeDir, path.join(root, "tmp")]) mkdirSync(dir, { recursive: true });
  const binary = path.join(dist, "nrf-factory");
  copyFileSync(BINARY, binary);
  writeFileSync(path.join(third, "nrfutil"), FAKE_LAUNCHER, { mode: 0o755 });
  writeFileSync(path.join(third, `nrfutil-${targetTriple()}-${CORE}.tar.gz`), `${CORE}\n`);
  writeFileSync(path.join(third, `nrfutil-device-${targetTriple()}-${DEVICE}.tar.gz`), `${DEVICE}\n`);

  const state = path.join(root, "state");
  const child = spawn(binary, ["-no-browser", "-addr", "127.0.0.1:0"], {
    cwd: root,
    env: {
      ...process.env,
      FAKE_DIR: fakeDir,
      TMPDIR: path.join(root, "tmp"),
      NRFUTIL_HOME: path.join(root, "shared-home"),
      NRF_FACTORY_STATE_DIR: state,
      NRF_FACTORY_CONFIG_DIR: path.join(root, "config"),
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  const instance: Instance = { child, url: "", root, fakeDir, state, console: [] };
  const started = new Promise<void>((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error(`no URL within 20s:\n${instance.console.join("")}`)), 20_000);
    child.stdout!.setEncoding("utf8").on("data", (chunk: string) => {
      instance.console.push(chunk);
      const match = /^nRF Factory: (\S+)$/m.exec(instance.console.join(""));
      if (match && !instance.url) {
        instance.url = match[1];
        clearTimeout(timer);
        resolve();
      }
    });
    child.stderr!.setEncoding("utf8").on("data", (chunk: string) => instance.console.push(chunk));
    child.on("exit", (code, signal) => {
      clearTimeout(timer);
      reject(new Error(`exited early (code ${code}, signal ${signal}):\n${instance.console.join("")}`));
    });
  });
  try {
    await started;
  } catch (error) {
    await stopInstance(instance);
    throw error;
  }
  return instance;
}

async function stopInstance(instance: Instance) {
  const child = instance.child;
  if (child.exitCode === null && child.signalCode === null) {
    const exited = new Promise<void>((resolve) => child.once("exit", () => resolve()));
    child.kill("SIGTERM");
    const timer = setTimeout(() => child.kill("SIGKILL"), 5_000);
    await exited;
    clearTimeout(timer);
  }
  rmSync(instance.root, { recursive: true, force: true });
}

test.describe("production startup installs nRF Util in the background", () => {
  test.skip(process.platform === "win32", "the fake launcher is a POSIX shell script");

  let instance: Instance | undefined;
  test.beforeEach(async () => {
    instance = await startProduction();
  });
  test.afterEach(async () => {
    if (instance) await stopInstance(instance);
    instance = undefined;
  });

  test("the page blocks flash and detect while installing, then shows the trace and unblocks", async ({ page }) => {
    if (!instance) throw new Error("the app did not start");
    const app: Instance = instance;
    await page.goto(app.url);
    await expect(page.locator("#toolMessage")).toHaveText(new RegExp(`^(${CHECKING}|${INSTALLING})$`));
    await expect.poll(() => existsSync(path.join(app.fakeDir, "started"))).toBe(true);

    await expect(page.locator("#toolMessage")).toHaveText(INSTALLING, { timeout: 10_000 });
    await expect(page.locator("#toolContact")).toHaveText(INSTALLING);
    await expect(page.locator("#toolContact")).toHaveClass(/pending/);
    await expect(page.locator("#toolStatus")).toHaveClass(/pending/);
    await expect(page.locator("#toolStatus .status-dot")).toHaveCSS("background-color", "rgb(138, 153, 166)");
    await page.setInputFiles("#firmware", firmwareFile());
    await expect(page.locator("#flashButton")).toBeDisabled();
    await expect(page.locator("#detectButton")).toBeDisabled();
    await expect(page.locator("#installButton")).toHaveCount(0);
    await expect(page.locator(".log-line.info", { hasText: START })).toHaveCount(1, { timeout: 10_000 });

    writeFileSync(path.join(app.fakeDir, "release"), "");
    await expect(page.locator(".log-line.success", { hasText: RESULT })).toHaveCount(1, { timeout: 15_000 });
    await expect(page.locator(".log-line.error", { hasText: RESULT })).toHaveCount(0);
    await expect(page.locator("#toolStatus")).not.toHaveClass(/pending/);
    await expect(page.locator("#toolMessage")).not.toHaveText(INSTALLING);
    await expect(page.locator("#toolContact")).toBeHidden();
    await expect(page.locator("#flashButton")).toBeEnabled();
    await expect(page.locator("#detectButton")).toBeEnabled();

    const calls = readFileSync(path.join(app.fakeDir, "calls"), "utf8").trim().split("\n");
    const homes = new Set(calls.map((line) => line.split("|")[0]));
    expect([...homes]).toHaveLength(1);
    expect([...homes][0].startsWith(app.state + path.sep)).toBe(true);
    expect(existsSync(path.join(app.root, "shared-home"))).toBe(false);
    expect(existsSync(path.join(app.fakeDir, "refused"))).toBe(false);
  });
});
