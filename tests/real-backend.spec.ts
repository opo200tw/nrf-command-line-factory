import { test, expect } from "@playwright/test";
import { AppState, TOKEN_MISMATCH, firmwareFile, realBackend, toolFile } from "./helpers";

// No page.route here: every /api call reaches the Go handlers. Only paths that
// work without nrfutil or a J-Link are exercised, so toolReady may be either value.
test.describe("real backend", () => {
  // These tests share one backend and its single busy lock, so parallel runs turn each other away with 409.
  test.describe.configure({ mode: "default" });

  test("initial /api/state comes from the backend and is rendered", async ({ page }) => {
    const stateResponse = page.waitForResponse(
      (response) => response.url().endsWith("/api/state") && response.request().method() === "GET",
    );
    await page.goto(realBackend().url);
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

  test("the -dev backend reports developer mode and the page shows the banner and the tool picker", async ({ page }) => {
    const stateResponse = page.waitForResponse(
      (response) => response.url().endsWith("/api/state") && response.request().method() === "GET",
    );
    await page.goto(realBackend().url);
    const state = (await (await stateResponse).json()) as AppState;
    expect(state.devMode).toBe(true);

    await expect(page.locator("#devBanner")).toHaveText("開發者模式：非生產設定");
    await expect(page.locator("#devBanner")).toBeVisible();
    await expect(page.locator('label[for="toolFile"]')).toBeVisible();
  });

  test("clear counters is handled by the backend", async ({ page }) => {
    const backend = realBackend();
    await page.goto(backend.url);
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

    const after = await page.request.get(`${backend.base}/api/state`, {
      headers: { "X-NRF-Factory-Token": backend.token },
    });
    expect(((await after.json()) as AppState).leftCount).toBe(0);
  });

  test("the page and one interaction raise no Content Security Policy errors", async ({ page }) => {
    const cspErrors: string[] = [];
    page.on("console", (message) => {
      if (message.type() === "error" && message.text().includes("Content Security Policy")) {
        cspErrors.push(message.text());
      }
    });
    await page.goto(realBackend().url);
    await expect(page.locator("#resetButton")).toBeEnabled();

    const resetResponse = page.waitForResponse(
      (response) => response.url().endsWith("/api/reset") && response.request().method() === "POST",
    );
    await page.locator("#resetButton").click();
    expect((await resetResponse).status()).toBe(200);
    await expect(page.locator("#terminal")).toContainText("L/R 成功計數已清除");

    expect(cspErrors).toEqual([]);
  });

  test("a POST without the page's Origin or token is refused before it reaches the handler", async ({ page }) => {
    const backend = realBackend();
    const refused = await page.request.post(`${backend.base}/api/reset`, {
      headers: { "X-NRF-Factory-Token": backend.token },
    });
    expect(refused.status()).toBe(403);
    expect(await refused.json()).toEqual({ error: "拒絕的請求：來源不符" });

    const noToken = await page.request.post(`${backend.base}/api/reset`, { headers: { Origin: backend.base } });
    expect(noToken.status()).toBe(403);
    expect(await noToken.json()).toEqual({ error: TOKEN_MISMATCH });

    const accepted = await page.request.post(`${backend.base}/api/reset`, {
      headers: { Origin: backend.base, "X-NRF-Factory-Token": backend.token },
    });
    expect(accepted.status()).toBe(200);
    expect(((await accepted.json()) as AppState).leftCount).toBe(0);
  });

  test("a non-.hex firmware is blocked in the page and rejected with 400 by the backend", async ({ page }) => {
    const backend = realBackend();
    await page.goto(backend.url);
    await expect(page.locator("#resetButton")).toBeEnabled();
    await page.setInputFiles("#firmware", firmwareFile("firmware.bin"));
    await expect(page.locator("#flashButton")).toBeDisabled();
    await expect(page.locator("#fileHint")).toHaveText("只支援 .hex 韌體，請重新選擇");

    const result = await page.evaluate(async (token) => {
      const headers = { "X-NRF-Factory-Token": token };
      const state = await (await fetch("/api/state", { cache: "no-store", headers })).json();
      const form = new FormData();
      form.append("side", "L");
      form.append("firmware", new Blob([":00000001FF\n"]), "firmware.bin");
      if (Array.isArray(state.projects) && state.projects.length > 0) form.append("project", state.projects[0].id);
      const response = await fetch("/api/flash", { method: "POST", body: form, headers });
      return { status: response.status, body: await response.json() };
    }, backend.token);
    expect(result).toEqual({ status: 400, body: { error: "第一版只支援 .hex 韌體" } });
  });

  test("uploading a script as the tool is rejected with 400 and leaves the command unchanged", async ({ page }) => {
    const backend = realBackend();
    const tokenHeader = { headers: { "X-NRF-Factory-Token": backend.token } };
    await page.goto(backend.url);
    await expect(page.locator("#resetButton")).toBeEnabled();
    const before = (await (await page.request.get(`${backend.base}/api/state`, tokenHeader)).json()) as AppState;

    const toolResponse = page.waitForResponse(
      (response) => response.url().endsWith("/api/tool") && response.request().method() === "POST",
    );
    await expect(page.locator('label[for="toolFile"]')).toBeVisible();
    await page.setInputFiles("#toolFile", toolFile("nrfutil"));
    const response = await toolResponse;
    expect(response.status()).toBe(400);
    expect(await response.json()).toEqual({ error: "不是 nrfutil 執行檔" });

    await expect(page.locator("#terminal .log-line.error").last()).toHaveText("不是 nrfutil 執行檔");
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    const after = (await (await page.request.get(`${backend.base}/api/state`, tokenHeader)).json()) as AppState;
    expect(after.command).toBe(before.command);
    expect(after.toolReady).toBe(before.toolReady);
  });
});
