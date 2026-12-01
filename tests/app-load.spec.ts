import { test, expect } from "@playwright/test";
import { gotoApp, defaultState, STATE_ROUTE, RESET_ROUTE } from "./helpers";

const UNCONFIRMED_NOTICE =
  "上次有一筆燒錄沒有得到結果（Demo Board、L 側、demo-left.hex、2026-03-04 05:06:07）：程式在燒錄中被結束，目標可能已經寫完也可能沒有，請重新燒錄那一片確認";

// Initial render + tool-status wiring. Owned by the harness; also acts as the
// smoke test that proves the mock contract (gotoApp / defaultState) works.
test.describe("app load", () => {
  test("renders the ready state from /api/state", async ({ page }) => {
    await gotoApp(page, {
      leftCount: 3,
      rightCount: 5,
      toolReady: true,
      toolMessage: "nrfutil 7.13.0 · device 2.7.6 · SEGGER J-Link V9.60 OK",
      version: "v9.9.9",
    });

    await expect(page.locator("#leftCount")).toHaveText("3");
    await expect(page.locator("#rightCount")).toHaveText("5");
    await expect(page.locator("#toolStatus")).toHaveClass(/ready/);
    await expect(page.locator("#toolMessage")).toContainText("SEGGER J-Link V9.60 OK");
    await expect(page.locator("#appVersion")).toHaveText("v9.9.9");
  });

  test("shows the not-ready tool status without the ready class", async ({ page }) => {
    await gotoApp(page, {
      toolReady: false,
      toolMessage: "找不到 nrfutil，請先安裝 Nordic nRF Util 與 device command",
    });

    await expect(page.locator("#toolStatus")).not.toHaveClass(/ready/);
    await expect(page.locator("#toolMessage")).toContainText("找不到 nrfutil");
  });

  test("goes offline when /api/state is unreachable", async ({ page }) => {
    // Do not use gotoApp here: we want the state route to fail from the start.
    await page.route(STATE_ROUTE, (route) => route.abort("failed"));
    await page.goto("/");

    await expect(page.locator("#toolMessage")).toContainText("無法連線本機服務");
    await expect(page.locator("#terminal")).toContainText("Failed to fetch");
    // Offline => every server-dependent action locks, not just flash.
    await expect(page.locator("#flashButton")).toBeDisabled();
    await expect(page.locator("#resetButton")).toBeDisabled();
    await expect(page.locator("#installButton")).toBeDisabled();
  });

  test("puts nRF Util setup and device detection above the firmware picker", async ({ page }) => {
    // The tool picker is laid out only in developer mode.
    await gotoApp(page, { devMode: true });

    // Visible controls, top to bottom. #toolFile and #firmware are hidden
    // inputs, so their wrapping labels stand in for them.
    const order = [
      'label[for="toolFile"]',
      "#detectButton",
      'label.file-drop[for="firmware"]',
      "#flashButton",
    ];
    const tops: number[] = [];
    for (const selector of order) {
      const box = await page.locator(selector).boundingBox();
      expect(box, `${selector} should be laid out`).not.toBeNull();
      tops.push(box!.y);
    }
    expect(tops, order.join(" < ")).toEqual([...tops].sort((a, b) => a - b));
    expect(new Set(tops).size, "no two controls share a row").toBe(order.length);

    // Both setup blocks live in the same wrapper, which precedes the firmware input.
    await expect(page.locator(".setup-block #toolFile")).toHaveCount(1);
    await expect(page.locator(".setup-block #detectButton")).toHaveCount(1);
    await expect(page.locator(".setup-block ~ label.file-drop #firmware")).toHaveCount(1);
  });

  test("flash button starts disabled with the selected side in its label", async ({ page }) => {
    await gotoApp(page);
    await expect(page.locator("#flashButton")).toBeDisabled();
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");
    // Sanity: defaultState is the shared baseline the other specs build on.
    expect(defaultState().leftCount).toBe(0);
  });

  test("shows an unconfirmed-flash notice once", async ({ page }) => {
    await gotoApp(page, { notices: [UNCONFIRMED_NOTICE] });

    const line = page.locator(".log-line", { hasText: "上次有一筆燒錄沒有得到結果" });
    await expect(line).toHaveCount(1);
    await expect(line).toHaveText(UNCONFIRMED_NOTICE);
    await expect(line).toHaveClass(/error/);
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");

    // A later render carrying the same notice must not log it again.
    await page.route(RESET_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(defaultState({ notices: [UNCONFIRMED_NOTICE] })),
      }),
    );
    await page.locator("#resetButton").click();
    await expect(page.locator("#terminal")).toContainText("L/R 成功計數已清除");
    await expect(line).toHaveCount(1);
  });

  test("shows no unconfirmed-flash notice when there is none", async ({ page }) => {
    await gotoApp(page);
    await expect(page.locator("#terminal")).toContainText("系統已啟動");
    await expect(page.locator(".log-line", { hasText: "上次有一筆燒錄沒有得到結果" })).toHaveCount(0);
  });
});
