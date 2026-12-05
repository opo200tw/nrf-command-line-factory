import { ChildProcess, execFileSync, spawn } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { createInterface } from "node:readline";
import type { FullConfig } from "@playwright/test";

const STARTUP_TIMEOUT_MS = 30_000;

// Answers the tool check only; real-backend.spec.ts never reaches a J-Link.
const FAKE_NRFUTIL = `#!/bin/sh
case "$1 $2" in
  "--version "*) echo "nrfutil 0.0.0-fake" ;;
  "device --version")
    if [ "$3" = "--json" ]; then
      echo '{"type":"info","data":{"dependencies":[{"name":"JlinkARM","version":"V9.99"}]}}'
    else
      echo "nrfutil-device 0.0.0-fake"
    fi
    ;;
  *) echo "fake nrfutil: refused $*" >&2; exit 3 ;;
esac
`;

function running(child: ChildProcess): boolean {
  // A spawn that failed has no pid and never emits "exit".
  return child.pid !== undefined && child.exitCode === null && child.signalCode === null;
}

function waitExit(child: ChildProcess, limitMs: number): Promise<boolean> {
  if (!running(child)) return Promise.resolve(true);
  return new Promise((resolve) => {
    const timer = setTimeout(() => {
      child.off("exit", onExit);
      resolve(false);
    }, limitMs);
    const onExit = () => {
      clearTimeout(timer);
      resolve(true);
    };
    child.once("exit", onExit);
  });
}

async function stop(child: ChildProcess): Promise<void> {
  if (!running(child)) return;
  child.kill("SIGTERM");
  if (await waitExit(child, 10_000)) return;
  child.kill("SIGKILL");
  if (!(await waitExit(child, 5_000))) throw new Error(`nRF Factory（pid ${child.pid}）在 SIGKILL 之後仍未結束`);
}

// Starts the app once for every spec and hands its printed URL (with the
// per-launch #token=) to real-backend.spec.ts through NRF_FACTORY_URL. A port
// that is already taken fails the run instead of testing an older process.
export default async function globalSetup(config: FullConfig): Promise<() => Promise<void>> {
  const baseURL = config.projects[0]?.use.baseURL;
  if (!baseURL) throw new Error("playwright.config.ts 沒有設定 baseURL");
  const authority = new URL(baseURL).host;
  const root = path.dirname(config.configFile ?? path.join(process.cwd(), "playwright.config.ts"));
  const binary = path.join(root, "tests", ".bin", "nrf-factory");

  execFileSync("go", ["build", "-o", binary, "./cmd/nrf-factory"], { cwd: root, stdio: "inherit" });

  // -dev keeps the tool upload open for real-backend.spec.ts. The state
  // directory must match STATE_DIR in playwright.config.ts, which clears its
  // unconfirmed-flash markers; both directories keep the server off the
  // developer's real run logs and station config. NRFUTIL_HOME and the fake
  // NRFUTIL_PATH keep a developer's own nRF Util installation (the shared
  // install directory) out of the run: -dev runs nrfutil with the caller's
  // environment unchanged.
  const fakeDir = mkdtempSync(path.join(os.tmpdir(), "nrf-factory-playwright-nrfutil-"));
  const toolEnv: Record<string, string> = { NRFUTIL_HOME: path.join(fakeDir, "home") };
  if (process.platform !== "win32") {
    const script = path.join(fakeDir, "nrfutil");
    writeFileSync(script, FAKE_NRFUTIL, { mode: 0o755 });
    toolEnv.NRFUTIL_PATH = script;
  }
  const child = spawn(binary, ["-dev", "-no-browser", "-addr", authority], {
    cwd: root,
    env: {
      ...process.env,
      ...toolEnv,
      NRF_FACTORY_STATE_DIR: path.join(os.tmpdir(), "nrf-factory-playwright-state"),
      NRF_FACTORY_CONFIG_DIR: path.join(root, "tests", ".bin", "config"),
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  // Covers the runner being killed on its own, which never reaches teardown
  // and would leave the app holding the port.
  process.on("exit", () => {
    if (running(child)) child.kill();
  });
  // Node does not emit "exit" when a signal's default action ends the process,
  // and the Playwright runner does not handle SIGTERM itself.
  process.once("SIGTERM", () => process.exit(143));
  let stderr = "";
  child.stderr?.setEncoding("utf8");
  child.stderr?.on("data", (chunk: string) => {
    stderr += chunk;
  });

  try {
    const printed = await new Promise<string>((resolve, reject) => {
      const timer = setTimeout(() => {
        reject(new Error(`nRF Factory 在 ${STARTUP_TIMEOUT_MS / 1000} 秒內沒有印出網址；stderr:\n${stderr}`));
      }, STARTUP_TIMEOUT_MS);
      child.once("error", (err) => {
        clearTimeout(timer);
        reject(new Error(`無法啟動 nRF Factory（${binary}）：${err.message}`));
      });
      child.once("exit", (code, signal) => {
        clearTimeout(timer);
        reject(
          new Error(
            `nRF Factory 無法在 ${authority} 啟動（結束碼 ${code ?? signal}）。若是埠已被佔用，` +
              `先用 lsof -nP -iTCP:${new URL(baseURL).port} -sTCP:LISTEN 找出佔用的行程並結束它；stderr:\n${stderr}`,
          ),
        );
      });
      createInterface({ input: child.stdout! }).on("line", (line) => {
        const match = /^nRF Factory: (\S+)$/.exec(line.trim());
        if (match) {
          clearTimeout(timer);
          resolve(match[1]);
        }
      });
    });

    const url = new URL(printed);
    if (url.host !== authority || !new URLSearchParams(url.hash.slice(1)).get("token")) {
      throw new Error(`nRF Factory 印出的網址不符預期：${printed}`);
    }
    process.env.NRF_FACTORY_URL = printed;
  } catch (err) {
    await stop(child);
    rmSync(fakeDir, { recursive: true, force: true });
    throw err;
  }

  return async () => {
    await stop(child);
    rmSync(fakeDir, { recursive: true, force: true });
  };
}
