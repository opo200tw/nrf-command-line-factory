import { test, expect, Page } from "@playwright/test";
import {
  gotoApp,
  defaultState,
  ndjson,
  firmwareFile,
  makeGate,
  AppState,
  ApiEvent,
  FLASH_ROUTE,
  INSTALL_ROUTE,
} from "./helpers";

// Elapsed-time display and long-wait notices while /api/flash or
// /api/install-device is in flight, driven by the page clock.
const WAIT_NOTICE = "已等待 30 秒，nrfutil 仍在執行…";
const TIMEOUT_NOTICE = /即將逾時/;

const SUCCESS: ApiEvent[] = [
  { level: "success", message: "L 側燒錄成功", done: true, success: true, state: defaultState({ leftCount: 1 }) },
];
const FAILURE: ApiEvent[] = [
  { level: "error", message: "燒錄失敗：找不到 J-Link", done: true, success: false, state: defaultState() },
];

async function openApp(page: Page, initial: Partial<AppState> = {}) {
  await page.clock.install({ time: new Date("2026-01-01T00:00:00Z") });
  const state = await gotoApp(page, initial);
  // Freeze page time so every second is advanced explicitly.
  await page.clock.pauseAt(new Date("2026-01-01T00:01:00Z"));
  return state;
}

async function holdRoute(page: Page, url: string, events: ApiEvent[]) {
  const gate = makeGate();
  await page.route(url, async (route) => {
    await gate.opened;
    await route.fulfill({ status: 200, contentType: "application/x-ndjson; charset=utf-8", body: ndjson(events) });
  });
  return gate;
}

async function startFlash(page: Page, events: ApiEvent[]) {
  await page.setInputFiles("#firmware", firmwareFile());
  const gate = await holdRoute(page, FLASH_ROUTE, events);
  // The button text changes before the page's state ping; the elapsed timer
  // only starts when the flash request is sent, so the clock must not be
  // advanced earlier.
  const submitted = page.waitForRequest(FLASH_ROUTE);
  await page.locator("#flashButton").click();
  await submitted;
  await expect(page.locator("#flashButton")).toHaveText("正在燒錄 L");
  return gate;
}

const notices = (page: Page, text: string | RegExp) => page.locator(".log-line", { hasText: text });

test.describe("flash progress", () => {
  test("flash button shows elapsed seconds that grow while the flash runs", async ({ page }) => {
    await openApp(page);
    const gate = await startFlash(page, SUCCESS);

    await page.clock.runFor(1000);
    await expect(page.locator("#flashButton")).toHaveText("正在燒錄 L · 1 秒");
    await page.clock.runFor(11_000);
    await expect(page.locator("#flashButton")).toHaveText("正在燒錄 L · 12 秒");

    gate.open();
    await expect(page.locator("#leftCount")).toHaveText("1");
  });

  test("elapsed text restores on success and the timer stops", async ({ page }) => {
    await openApp(page);
    const gate = await startFlash(page, SUCCESS);
    await page.clock.runFor(5000);
    await expect(page.locator("#flashButton")).toHaveText("正在燒錄 L · 5 秒");

    gate.open();
    await expect(page.locator("#leftCount")).toHaveText("1");
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");

    await page.clock.runFor(60_000);
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");
    await expect(notices(page, WAIT_NOTICE)).toHaveCount(0);
  });

  test("elapsed timer is cleared when the flash fails", async ({ page }) => {
    await openApp(page);
    const gate = await startFlash(page, FAILURE);
    await page.clock.runFor(3000);
    await expect(page.locator("#flashButton")).toHaveText("正在燒錄 L · 3 秒");

    gate.open();
    await expect(page.locator(".log-line.error")).toContainText("燒錄失敗");
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");

    await page.clock.runFor(60_000);
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");
    await expect(notices(page, WAIT_NOTICE)).toHaveCount(0);
  });

  test("30-second wait notice appears exactly once", async ({ page }) => {
    await openApp(page);
    const gate = await startFlash(page, SUCCESS);

    await page.clock.runFor(29_000);
    await expect(page.locator("#flashButton")).toHaveText("正在燒錄 L · 29 秒");
    await expect(notices(page, WAIT_NOTICE)).toHaveCount(0);

    await page.clock.runFor(1000);
    await expect(notices(page, WAIT_NOTICE)).toHaveCount(1);
    await expect(notices(page, WAIT_NOTICE)).toHaveClass(/info/);

    await page.clock.runFor(60_000);
    await expect(page.locator("#flashButton")).toHaveText("正在燒錄 L · 90 秒");
    await expect(notices(page, WAIT_NOTICE)).toHaveCount(1);

    gate.open();
    await expect(page.locator("#leftCount")).toHaveText("1");
  });

  test("timeout notice appears once at 80% of flashTimeoutSeconds", async ({ page }) => {
    await openApp(page, { flashTimeoutSeconds: 300 });
    const gate = await startFlash(page, SUCCESS);

    await page.clock.runFor(239_000);
    await expect(page.locator("#flashButton")).toHaveText("正在燒錄 L · 239 秒");
    await expect(notices(page, TIMEOUT_NOTICE)).toHaveCount(0);

    await page.clock.runFor(1000);
    await expect(notices(page, TIMEOUT_NOTICE)).toHaveCount(1);
    await expect(notices(page, TIMEOUT_NOTICE)).toHaveText("即將逾時（上限 5 分鐘），逾時後會自動停止");
    await expect(notices(page, TIMEOUT_NOTICE)).toHaveClass(/info/);

    await page.clock.runFor(30_000);
    await expect(notices(page, TIMEOUT_NOTICE)).toHaveCount(1);

    gate.open();
    await expect(page.locator("#leftCount")).toHaveText("1");
  });

  test("no timeout notice when the state has no flashTimeoutSeconds", async ({ page }) => {
    await openApp(page);
    const gate = await startFlash(page, SUCCESS);

    await page.clock.runFor(600_000);
    await expect(page.locator("#flashButton")).toHaveText("正在燒錄 L · 600 秒");
    await expect(notices(page, TIMEOUT_NOTICE)).toHaveCount(0);

    gate.open();
    await expect(page.locator("#leftCount")).toHaveText("1");
  });

  test("install button shows elapsed seconds while installing", async ({ page }) => {
    await openApp(page, { deviceReady: false, installTimeoutSeconds: 600 });
    const gate = await holdRoute(page, INSTALL_ROUTE, [
      { level: "success", message: "device 命令安裝完成", done: true, success: true, state: defaultState({ deviceReady: false }) },
    ]);

    await page.locator("#installButton").click();
    await expect(page.locator("body")).toHaveClass(/busy/);
    await page.clock.runFor(7000);
    await expect(page.locator("#installButton")).toHaveText("安裝 device 命令 · 7 秒");

    await page.clock.runFor(473_000);
    await expect(notices(page, TIMEOUT_NOTICE)).toHaveText("即將逾時（上限 10 分鐘），逾時後會自動停止");

    gate.open();
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(page.locator("#installButton")).toHaveText("安裝 device 命令");
    await page.clock.runFor(5000);
    await expect(page.locator("#installButton")).toHaveText("安裝 device 命令");
  });
});
