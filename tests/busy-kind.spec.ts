import { expect, test, Page } from "@playwright/test";
import {
  defaultState,
  firmwareFile,
  gotoApp,
  ndjson,
  AppState,
  FLASH_ROUTE,
  STATE_ROUTE,
} from "./helpers";

const POLL_MS = 3000;

const flashButton = (page: Page) => page.locator("#flashButton");
const busyMark = (page: Page) => page.locator("#busyMark");

const dispatchBeforeUnload = (page: Page) =>
  page.evaluate(() => {
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  });

async function openApp(page: Page, initial: Partial<AppState> = {}) {
  await page.clock.install({ time: new Date("2026-01-01T00:00:00Z") });
  const state = await gotoApp(page, initial);
  await page.clock.pauseAt(new Date("2026-01-01T00:01:00Z"));
  return state;
}

async function recordBusyTexts(page: Page) {
  await page.evaluate(() => {
    const seen: string[] = [];
    (window as unknown as { busyTexts: string[] }).busyTexts = seen;
    const record = () => {
      seen.push(document.querySelector("#flashButton")!.textContent || "");
      seen.push((document.querySelector("#busyMark") as HTMLElement).innerText);
    };
    const observer = new MutationObserver(record);
    for (const id of ["#flashButton", "#busyMark"]) {
      observer.observe(document.querySelector(id)!, { childList: true, characterData: true, subtree: true });
    }
    observer.observe(document.body, { attributes: true, attributeFilter: ["class"] });
  });
}

const recordedBusyTexts = (page: Page) =>
  page.evaluate(() => (window as unknown as { busyTexts: string[] }).busyTexts);

async function expectNeutralBusy(page: Page) {
  await expect(page.locator("body")).toHaveClass(/busy/);
  await expect(flashButton(page)).toHaveText("工作進行中");
  await expect(busyMark(page)).toBeVisible();
  await expect(busyMark(page)).toHaveText("BUSY", { useInnerText: true });
}

test.describe("busy display by kind", () => {
  test("the startup nRF Util install is not shown as busy and does not prevent beforeunload", async ({ page }) => {
    await openApp(page, { toolReady: false, toolBlocked: true, toolPending: true, toolMessage: "正在安裝 nRF Util…" });
    await page.setInputFiles("#firmware", firmwareFile());

    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(busyMark(page)).toBeHidden();
    await expect(flashButton(page)).toHaveText("開始燒錄 L");
    await expect(flashButton(page)).toBeDisabled();
    expect(await dispatchBeforeUnload(page)).toBe(false);
  });

  test("busy started by another client shows neutral wording, never prevents beforeunload, and returns to idle", async ({ page }) => {
    const state = await openApp(page);
    await recordBusyTexts(page);

    state.busy = true;
    await page.clock.runFor(POLL_MS);
    await expectNeutralBusy(page);
    expect(await dispatchBeforeUnload(page)).toBe(false);

    state.busy = false;
    await page.clock.runFor(POLL_MS);
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(flashButton(page)).toHaveText("開始燒錄 L");
    expect(await dispatchBeforeUnload(page)).toBe(false);

    const texts = await recordedBusyTexts(page);
    expect(texts.filter((text) => /正在燒錄|programming/i.test(text))).toEqual([]);
  });

  test("busy from another client after this page's own flash shows neutral wording", async ({ page }) => {
    const state = await openApp(page);
    await page.route(FLASH_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/x-ndjson; charset=utf-8",
        body: ndjson([
          { level: "success", message: "L 側燒錄成功", done: true, success: true, state: defaultState({ leftCount: 1 }) },
        ]),
      }),
    );
    await page.setInputFiles("#firmware", firmwareFile());
    await page.locator("#flashButton").click();
    await expect(page.locator("#leftCount")).toHaveText("1");
    await expect(page.locator("body")).not.toHaveClass(/busy/);

    state.leftCount = 1;
    state.busy = true;
    await page.clock.runFor(POLL_MS);
    await expectNeutralBusy(page);
    expect(await dispatchBeforeUnload(page)).toBe(false);
  });

  test("a page made visible again reads the state without waiting for the poll", async ({ page }) => {
    const state = await openApp(page);
    state.busy = true;
    await page.clock.runFor(POLL_MS);
    await expectNeutralBusy(page);

    state.busy = false;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(flashButton(page)).toHaveText("開始燒錄 L");
  });

  test("a stopped service with a busy last state leaves busy, does not prevent beforeunload, and recovers on reconnect", async ({ page }) => {
    const state = await openApp(page, { busy: true });
    await expectNeutralBusy(page);

    const offline = (route: import("@playwright/test").Route) => route.abort("failed");
    await page.route(STATE_ROUTE, offline);
    await page.clock.runFor(POLL_MS);
    await expect(page.locator("#toolMessage")).toContainText("本機服務已停止");
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(flashButton(page)).toHaveText("開始燒錄 L");
    await expect(flashButton(page)).toBeDisabled();
    expect(await dispatchBeforeUnload(page)).toBe(false);

    await page.unroute(STATE_ROUTE, offline);
    await page.clock.runFor(POLL_MS);
    await expect(page.locator("#toolMessage")).toHaveText(state.toolMessage);
    await expectNeutralBusy(page);
  });
});
