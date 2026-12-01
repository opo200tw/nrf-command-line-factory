import { test, expect } from "@playwright/test";
import { AppState, firmwareFile } from "./helpers";

// No page.route here: every /api call reaches the Go handlers. Only paths that
// work without nrfutil or a J-Link are exercised, so toolReady may be either value.
test.describe("real backend", () => {
  test("initial /api/state comes from the backend and is rendered", async ({ page }) => {
    const stateResponse = page.waitForResponse(
      (response) => response.url().endsWith("/api/state") && response.request().method() === "GET",
    );
    await page.goto("/");
    const response = await stateResponse;
    expect(response.status()).toBe(200);
    const state = (await response.json()) as AppState;
    expect(typeof state.toolReady).toBe("boolean");
    expect(state.busy).toBe(false);

    await expect(page.locator("#toolMessage")).toHaveText(state.toolMessage);
    await expect(page.locator("#appVersion")).toHaveText(state.version || "—");
    await expect(page.locator("#leftCount")).toHaveText(String(state.leftCount));
    await expect(page.locator("#rightCount")).toHaveText(String(state.rightCount));
    if (state.toolReady) await expect(page.locator("#toolStatus")).toHaveClass(/ready/);
    else await expect(page.locator("#toolStatus")).not.toHaveClass(/ready/);
  });

  test("clear counters is handled by the backend", async ({ page }) => {
    await page.goto("/");
    await expect(page.locator("#resetButton")).toBeEnabled();

    const resetResponse = page.waitForResponse(
      (response) => response.url().endsWith("/api/reset") && response.request().method() === "POST",
    );
    await page.locator("#resetButton").click();
    const response = await resetResponse;
    expect(response.status()).toBe(200);
    const state = (await response.json()) as AppState;
    expect(state.leftCount).toBe(0);
    expect(state.rightCount).toBe(0);

    await expect(page.locator("#terminal")).toContainText("L/R 成功計數已清除");
    await expect(page.locator("#leftCount")).toHaveText("0");
    await expect(page.locator("#rightCount")).toHaveText("0");

    const after = await page.request.get("/api/state");
    expect(((await after.json()) as AppState).leftCount).toBe(0);
  });

  test("a POST without the page's Origin is refused before it reaches the handler", async ({ page, baseURL }) => {
    const refused = await page.request.post("/api/reset");
    expect(refused.status()).toBe(403);
    expect(await refused.json()).toEqual({ error: "拒絕的請求：來源不符" });

    const accepted = await page.request.post("/api/reset", { headers: { Origin: baseURL! } });
    expect(accepted.status()).toBe(200);
    expect(((await accepted.json()) as AppState).leftCount).toBe(0);
  });

  test("uploading a non-.hex firmware is rejected with 400 and shown as an error", async ({ page }) => {
    await page.goto("/");
    await expect(page.locator("#resetButton")).toBeEnabled();
    await page.setInputFiles("#firmware", firmwareFile("firmware.bin"));
    await expect(page.locator("#flashButton")).toBeEnabled();

    const flashResponse = page.waitForResponse(
      (response) => response.url().endsWith("/api/flash") && response.request().method() === "POST",
    );
    await page.locator("#flashButton").click();
    const response = await flashResponse;
    expect(response.status()).toBe(400);
    expect(await response.json()).toEqual({ error: "第一版只支援 .hex 韌體" });

    await expect(page.locator("#terminal .log-line.error").last()).toHaveText("第一版只支援 .hex 韌體");
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(page.locator("#flashButton")).toBeEnabled();
  });
});
