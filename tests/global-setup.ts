import { execFileSync, spawn } from "node:child_process";
import os from "node:os";
import path from "node:path";
import { createInterface } from "node:readline";
import type { FullConfig } from "@playwright/test";

const STARTUP_TIMEOUT_MS = 30_000;

// Starts the app once for every spec and hands its printed URL (with the
// per-launch #token=) to real-backend.spec.ts through NRF_FACTORY_URL. A port
// that is already taken fails the run instead of testing an older process.
export default async function globalSetup(config: FullConfig): Promise<void> {
  const baseURL = config.projects[0]?.use.baseURL;
  if (!baseURL) throw new Error("playwright.config.ts 沒有設定 baseURL");
  const authority = new URL(baseURL).host;
  const root = path.dirname(config.configFile ?? path.join(process.cwd(), "playwright.config.ts"));
  const binary = path.join(root, "tests", ".bin", "nrf-factory");

  execFileSync("go", ["build", "-o", binary, "./cmd/nrf-factory"], { cwd: root, stdio: "inherit" });

  // -dev keeps the tool upload open for real-backend.spec.ts. The state
  // directory must match STATE_DIR in playwright.config.ts, which clears its
  // unconfirmed-flash markers; both directories keep the server off the
  // developer's real run logs and station config.
  const child = spawn(binary, ["-dev", "-no-browser", "-addr", authority], {
    cwd: root,
    env: {
      ...process.env,
      NRF_FACTORY_STATE_DIR: path.join(os.tmpdir(), "nrf-factory-playwright-state"),
      NRF_FACTORY_CONFIG_DIR: path.join(root, "tests", ".bin", "config"),
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let stderr = "";
  child.stderr.setEncoding("utf8");
  child.stderr.on("data", (chunk: string) => {
    stderr += chunk;
  });

  const printed = await new Promise<string>((resolve, reject) => {
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      reject(new Error(`nRF Factory 在 ${STARTUP_TIMEOUT_MS / 1000} 秒內沒有印出網址；stderr:\n${stderr}`));
    }, STARTUP_TIMEOUT_MS);
    child.once("exit", (code, signal) => {
      clearTimeout(timer);
      reject(
        new Error(
          `nRF Factory 無法在 ${authority} 啟動（結束碼 ${code ?? signal}）。若是埠已被佔用，` +
            `先用 lsof -nP -iTCP:${new URL(baseURL).port} -sTCP:LISTEN 找出佔用的行程並結束它；stderr:\n${stderr}`,
        ),
      );
    });
    createInterface({ input: child.stdout }).on("line", (line) => {
      const match = /^nRF Factory: (\S+)$/.exec(line.trim());
      if (match) {
        clearTimeout(timer);
        resolve(match[1]);
      }
    });
  });

  const url = new URL(printed);
  if (url.host !== authority || !new URLSearchParams(url.hash.slice(1)).get("token")) {
    child.kill("SIGKILL");
    throw new Error(`nRF Factory 印出的網址不符預期：${printed}`);
  }
  process.env.NRF_FACTORY_URL = printed;
  process.env.NRF_FACTORY_PID = String(child.pid);
}
