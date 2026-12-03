import { expect, test, Page } from "@playwright/test";
import { defaultState, gotoApp, makeGate, ndjson, INSTALL_ROUTE } from "./helpers";

const flashButton = (page: Page) => page.locator("#flashButton");
const busyMark = (page: Page) => page.locator("#busyMark");

const dispatchBeforeUnload = (page: Page) =>
  page.evaluate(() => {
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  });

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

test.describe("busy display by kind", () => {
  test("installing the device command shows install wording, not flashing", async ({ page }) => {
    await gotoApp(page, { deviceReady: false });
    const gate = makeGate();
    await page.route(INSTALL_ROUTE, async (route) => {
      await gate.opened;
      await route.fulfill({
        status: 200,
        contentType: "application/x-ndjson; charset=utf-8",
        body: ndjson([
          { level: "success", message: "device 命令安裝完成", done: true, success: true, state: defaultState() },
        ]),
      });
    });

    await page.locator("#installButton").click();

    await expect(page.locator("body")).toHaveClass(/busy/);
    await expect(flashButton(page)).toHaveText(/^正在安裝 device 命令/);
    await expect(flashButton(page)).not.toContainText("燒錄");
    await expect(busyMark(page)).toBeVisible();
    await expect(busyMark(page)).toHaveText("INSTALLING", { useInnerText: true });
    await expect(busyMark(page)).not.toHaveText(/programming/i, { useInnerText: true });

    gate.open();

    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(flashButton(page)).toHaveText("開始燒錄 L");
    await expect(busyMark(page)).toBeHidden();
  });

  test("busy started by another client shows neutral wording and returns to idle", async ({ page }) => {
    const state = await gotoApp(page);
    await recordBusyTexts(page);

    state.busy = true;
    await expect(page.locator("body")).toHaveClass(/busy/, { timeout: 8000 });
    await expect(flashButton(page)).toHaveText("工作進行中");
    await expect(busyMark(page)).toBeVisible();
    await expect(busyMark(page)).toHaveText("BUSY", { useInnerText: true });
    expect(await dispatchBeforeUnload(page)).toBe(true);

    state.busy = false;
    await expect(page.locator("body")).not.toHaveClass(/busy/, { timeout: 8000 });
    await expect(flashButton(page)).toHaveText("開始燒錄 L");

    const texts = await recordedBusyTexts(page);
    expect(texts.filter((text) => /正在燒錄|programming/i.test(text))).toEqual([]);
  });

  test("beforeunload is not prevented once busy from another client has cleared", async ({ page }) => {
    const state = await gotoApp(page, { busy: true });
    await expect(page.locator("body")).toHaveClass(/busy/);

    state.busy = false;
    await expect(page.locator("body")).not.toHaveClass(/busy/, { timeout: 8000 });

    const prevented = await page.evaluate(() => {
      const event = new Event("beforeunload", { cancelable: true });
      window.dispatchEvent(event);
      return { defaultPrevented: event.defaultPrevented, returnValue: (event as BeforeUnloadEvent).returnValue };
    });
    expect(prevented.defaultPrevented).toBe(false);
    expect(prevented.returnValue).not.toBe("");
  });
});
