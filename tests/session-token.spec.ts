import { test, expect, Request } from "@playwright/test";
import {
  DETECT_ROUTE,
  RESET_ROUTE,
  STATE_ROUTE,
  TEST_TOKEN,
  TOKEN_MISMATCH,
  defaultState,
  gotoApp,
} from "./helpers";

test.describe("session token", () => {
  test("every /api request carries the token from the URL fragment", async ({ page }) => {
    const apiRequests: Request[] = [];
    page.on("request", (request) => {
      if (new URL(request.url()).pathname.startsWith("/api/")) apiRequests.push(request);
    });
    await page.route(RESET_ROUTE, (route) =>
      route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(defaultState()) }),
    );
    await page.route(DETECT_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          jlink: { found: true, message: "J-Link：已連接" },
          mcu: { found: true, message: "MCU：已連接" },
        }),
      }),
    );

    await gotoApp(page);
    await page.locator("#resetButton").click();
    await expect(page.locator("#terminal")).toContainText("L/R 成功計數已清除");
    await page.locator("#detectButton").click();
    await expect(page.locator("#detectMCU")).toHaveText("MCU：已連接");

    const paths = apiRequests.map((request) => `${request.method()} ${new URL(request.url()).pathname}`);
    expect(paths).toEqual(expect.arrayContaining(["GET /api/state", "POST /api/reset", "POST /api/detect"]));
    for (const request of apiRequests) {
      expect(await request.headerValue("x-nrf-factory-token"), `${request.method()} ${request.url()}`).toBe(TEST_TOKEN);
    }
  });

  test("a 403 from /api/state shows the token message instead of a stopped service", async ({ page }) => {
    let stateCalls = 0;
    await page.route(STATE_ROUTE, (route) => {
      stateCalls += 1;
      return route.fulfill({
        status: 403,
        contentType: "application/json; charset=utf-8",
        body: JSON.stringify({ error: TOKEN_MISMATCH }),
      });
    });
    await page.goto("/");

    await expect(page.locator("#toolMessage")).toHaveText(TOKEN_MISMATCH);
    await expect(page.locator("#toolStatus")).not.toHaveClass(/ready/);
    await expect(page.locator("#flashButton")).toBeDisabled();
    await expect(page.locator("#resetButton")).toBeDisabled();

    await expect.poll(() => stateCalls, { timeout: 10_000 }).toBeGreaterThan(1);
    await expect(page.locator("#toolMessage")).toHaveText(TOKEN_MISMATCH);
    await expect(page.locator("#toolMessage")).not.toContainText("本機服務已停止");
  });

  test("a malformed token in the fragment is sent as empty and shows the token message", async ({ page }) => {
    const sentTokens: (string | null)[] = [];
    await page.route(STATE_ROUTE, (route) => {
      sentTokens.push(route.request().headers()["x-nrf-factory-token"] ?? null);
      return route.fulfill({
        status: 403,
        contentType: "application/json; charset=utf-8",
        body: JSON.stringify({ error: TOKEN_MISMATCH }),
      });
    });
    await page.goto("/#token=%E4%B8%AD");

    await expect(page.locator("#toolMessage")).toHaveText(TOKEN_MISMATCH);
    expect(sentTokens.length).toBeGreaterThan(0);
    for (const token of sentTokens) expect(token).toBe("");
  });
});
