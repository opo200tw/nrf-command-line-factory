import { test, expect } from "@playwright/test";
import { gotoApp, defaultState, ndjson, toolFile, makeGate, TOOL_ROUTE, INSTALL_ROUTE } from "./helpers";

// Tool-setup panel: uploading an nrfutil executable (#toolFile -> POST /api/tool),
// installing the device command (#installButton -> POST /api/install-device), and
// the resulting tool status / command-path display. Mirrors the toolFile "change"
// handler, the installButton click handler, and the command-path branch of
// renderState() in cmd/nrf-factory/web/index.html.
test.describe("tool setup", () => {
  test("uploading a tool file succeeds and shows the ready state", async ({ page }) => {
    await gotoApp(page, {
      devMode: true,
      toolReady: false,
      toolMessage: "找不到 nrfutil，請先安裝 Nordic nRF Util 與 device command",
    });

    await page.route(TOOL_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(
          defaultState({
            devMode: true,
            toolReady: true,
            toolMessage: "nrfutil 7.13.0 · device 2.7.6 · SEGGER J-Link V9.60 OK",
            command: "/tmp/nrf-factory-tool-1234567890/nrfutil-0987654321",
            toolSource: "upload",
          }),
        ),
      }),
    );

    await expect(page.locator('label[for="toolFile"]')).toBeVisible();
    await page.setInputFiles("#toolFile", toolFile("nrfutil"));

    await expect(page.locator(".log-line", { hasText: "指定 nrfutil：nrfutil，驗證中…" })).toHaveClass(/info/);
    await expect(page.locator(".log-line.success")).toContainText("工具就緒：");
    await expect(page.locator("#toolStatus")).toHaveClass(/ready/);
    await expect(page.locator("#toolMessage")).toContainText("SEGGER J-Link V9.60 OK");
    // renderState overwrites the picked filename with the resolved command's basename.
    await expect(page.locator("#toolFileName")).toHaveText("nrfutil-0987654321");
    await expect(page.locator("#toolFileHint")).toHaveText("使用上傳的 nrfutil");
    await expect(page.locator('label[for="toolFile"]')).toBeVisible();
  });

  test("uploading a tool file that is still missing logs the shortfall", async ({ page }) => {
    await gotoApp(page, {
      devMode: true,
      toolReady: false,
      toolMessage: "找不到 nrfutil，請先安裝 Nordic nRF Util 與 device command",
    });

    await page.route(TOOL_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(
          defaultState({
            devMode: true,
            toolReady: false,
            toolMessage: "缺少 nrfutil device command；請執行 nrfutil install device=2.19.4",
            command: "nrfutil",
          }),
        ),
      }),
    );

    await page.setInputFiles("#toolFile", toolFile());

    await expect(page.locator(".log-line.error")).toContainText("仍缺：");
    await expect(page.locator("#toolStatus")).not.toHaveClass(/ready/);
  });

  test("HTTP error response while uploading logs the server's error message", async ({ page }) => {
    await gotoApp(page, { devMode: true });

    await page.route(TOOL_ROUTE, (route) =>
      route.fulfill({
        status: 400,
        contentType: "application/json",
        body: JSON.stringify({ error: "無法儲存 nrfutil 執行檔" }),
      }),
    );

    await page.setInputFiles("#toolFile", toolFile());

    await expect(page.locator(".log-line.error")).toContainText("無法儲存 nrfutil 執行檔");
  });

  test("installing the device command succeeds and shows the ready state", async ({ page }) => {
    await gotoApp(page, {
      toolReady: false,
      deviceReady: false,
      toolMessage: "缺少 nrfutil device command；請執行 nrfutil install device=2.19.4",
    });

    await page.route(INSTALL_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/x-ndjson; charset=utf-8",
        body: ndjson([
          { level: "info", message: "安裝 nrfutil device 命令（2.19.4）…" },
          {
            level: "success",
            message: "device 命令安裝完成",
            done: true,
            success: true,
            state: defaultState({ toolReady: true, toolMessage: "nrfutil 7.13.0 · device 2.7.6 · SEGGER J-Link V9.60 OK" }),
          },
        ]),
      }),
    );

    await page.locator("#installButton").click();

    await expect(page.locator("#terminal")).toContainText("開始安裝 nrfutil device 命令…（下載需一點時間）");
    await expect(page.locator(".log-line.success")).toContainText("device 命令安裝完成");
    await expect(page.locator("#toolStatus")).toHaveClass(/ready/);
    await expect(page.locator("#toolMessage")).toContainText("SEGGER J-Link V9.60 OK");
    // Now that the device command is installed, the button greys out.
    await expect(page.locator("#installButton")).toBeDisabled();
    await expect(page.locator("#installButton")).toHaveText("device 命令已安裝");
  });

  test("busy lock: installing disables inputs mid-request, then releases on completion", async ({ page }) => {
    await gotoApp(page, { deviceReady: false });

    // No pre-ping before POSTing /api/install-device (unlike flash/tool), so the
    // busy lock is driven purely by the gated response below.
    const gate = makeGate();
    await page.route(INSTALL_ROUTE, async (route) => {
      await gate.opened;
      await route.fulfill({
        status: 200,
        contentType: "application/x-ndjson; charset=utf-8",
        body: ndjson([
          {
            level: "success",
            message: "device 命令安裝完成",
            done: true,
            success: true,
            state: defaultState(),
          },
        ]),
      });
    });

    await page.locator("#installButton").click();

    await expect(page.locator("#installButton")).toBeDisabled();
    await expect(page.locator("#firmware")).toBeDisabled();
    await expect(page.locator("#resetButton")).toBeDisabled();
    await expect(page.locator('.station[data-side="L"]')).toBeDisabled();
    await expect(page.locator('.station[data-side="R"]')).toBeDisabled();
    await expect(page.locator("body")).toHaveClass(/busy/);

    gate.open();

    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(page.locator("#firmware")).toBeEnabled();
  });

  test("installing fails with an HTTP error and logs the message", async ({ page }) => {
    await gotoApp(page, { deviceReady: false });

    await page.route(INSTALL_ROUTE, (route) =>
      route.fulfill({
        status: 500,
        contentType: "application/json",
        body: JSON.stringify({ error: "安裝失敗：network down" }),
      }),
    );

    await page.locator("#installButton").click();

    await expect(page.locator(".log-line.error")).toContainText("安裝失敗：network down");
  });

  test("install button is greyed out when the device command is already installed", async ({ page }) => {
    await gotoApp(page, { deviceReady: true });

    await expect(page.locator("#installButton")).toBeDisabled();
    await expect(page.locator("#installButton")).toHaveText("device 命令已安裝");
  });

  test("install button is enabled when the device command is missing", async ({ page }) => {
    await gotoApp(page, {
      toolReady: false,
      deviceReady: false,
      toolMessage: "缺少 nrfutil device command；請執行 nrfutil install device=2.19.4",
    });

    await expect(page.locator("#installButton")).toBeEnabled();
    await expect(page.locator("#installButton")).toHaveText("安裝 device 命令");
  });

  test("loading with a bundled 3rd/ command shows the bundled hint", async ({ page }) => {
    await gotoApp(page, { devMode: true, command: "/opt/app/3rd/nrfutil", toolSource: "bundled" });

    await expect(page.locator('label[for="toolFile"]')).toBeVisible();
    await expect(page.locator("#toolFileName")).toHaveText("nrfutil");
    await expect(page.locator("#toolFileHint")).toContainText("使用內附的 nrfutil");
  });
});

test.describe("developer mode", () => {
  test("production mode hides the tool picker and asks for an engineer when the tool is missing", async ({ page }) => {
    await gotoApp(page, {
      toolReady: false,
      deviceReady: false,
      toolMissing: true,
      toolMessage: "找不到 nrfutil，請先安裝 Nordic nRF Util 與 device command",
    });

    await expect(page.locator('label[for="toolFile"]')).toBeHidden();
    await expect(page.locator("#toolContact")).toBeVisible();
    await expect(page.locator("#toolContact")).toHaveText("找不到 nrfutil，請聯絡工程人員");
    await expect(page.locator("#devBanner")).toBeHidden();
    await expect(page.locator("#installButton")).toBeVisible();
  });

  test("a missing nrfutil hides the tool source in both modes", async ({ page }) => {
    const toolMessage = "找不到 nrfutil，請先安裝 Nordic nRF Util 與 device command";
    const state = await gotoApp(page, { toolReady: false, deviceReady: false, toolMissing: true, toolMessage });

    await expect(page.locator("#toolSource")).toBeHidden();
    await expect(page.getByText("使用 PATH 上的 nrfutil")).toBeHidden();
    await expect(page.locator("#toolContact")).toBeVisible();

    state.devMode = true;
    await expect(page.locator("#devBanner")).toBeVisible({ timeout: 10_000 });
    await expect(page.locator("#toolSource")).toBeHidden();
    await expect(page.getByText("使用 PATH 上的 nrfutil")).toBeHidden();
    await expect(page.locator("#toolContact")).toBeHidden();
    await expect(page.locator("#toolMessage")).toHaveText(toolMessage);
  });

  test("production mode keeps the J-Link status and shows no engineer notice when nrfutil is found", async ({ page }) => {
    const toolMessage =
      "偵測到 SEGGER J-Link 但讀不到安裝版本，請重新安裝 J-Link Software（SEGGER 官網），請至 SEGGER 官網下載 J-Link Software and Documentation Pack。裝到標準路徑後重開程式";
    await gotoApp(page, { toolReady: false, deviceReady: true, toolMessage, command: "/opt/app/3rd/nrfutil" });

    await expect(page.locator("#toolMessage")).toHaveText(toolMessage);
    await expect(page.locator("#toolStatus")).not.toHaveClass(/ready/);
    await expect(page.locator("#toolContact")).toBeHidden();
    await expect(page.locator('label[for="toolFile"]')).toBeHidden();
  });

  test("production mode shows which nrfutil is in use without the file picker", async ({ page }) => {
    await gotoApp(page, { command: "/opt/app/3rd/nrfutil", toolSource: "bundled" });

    await expect(page.locator("#toolSource")).toBeVisible();
    await expect(page.locator("#toolFileName")).toHaveText("nrfutil");
    await expect(page.locator("#toolFileHint")).toHaveText("使用內附的 nrfutil");
    await expect(page.locator('label[for="toolFile"]')).toBeHidden();
    await expect(page.locator("#installButton")).toBeVisible();
  });

  test("production mode names a pinned nrfutil as the configured one", async ({ page }) => {
    await gotoApp(page, { command: "/opt/tools/nrfutil", toolSource: "pinned" });

    await expect(page.locator("#toolSource")).toBeVisible();
    await expect(page.locator("#toolFileName")).toHaveText("nrfutil");
    await expect(page.locator("#toolFileHint")).toHaveText("使用設定的 nrfutil");
    await expect(page.locator("#toolContact")).toBeHidden();
  });

  for (const [name, message] of [
    ["a changed pinned nrfutil", "nrfutil 已被更換（雜湊不符），請工程師重新設定"],
    ["an unreadable config", "nrfutil 設定檔無法讀取，請工程師重新設定"],
  ]) {
    test(`${name} shows the engineer notice and no tool source in both modes`, async ({ page }) => {
      const state = await gotoApp(page, {
        toolReady: false,
        deviceReady: false,
        toolBlocked: true,
        toolMessage: message,
        command: "",
      });

      await expect(page.locator("#toolMessage")).toHaveText(message);
      await expect(page.locator("#toolContact")).toBeVisible();
      await expect(page.locator("#toolContact")).toHaveText(message);
      await expect(page.locator("#toolSource")).toBeHidden();
      await expect(page.getByText("找不到 nrfutil，請聯絡工程人員")).toBeHidden();

      state.devMode = true;
      await expect(page.locator("#devBanner")).toBeVisible({ timeout: 10_000 });
      await expect(page.locator("#toolContact")).toHaveText(message);
      await expect(page.locator("#toolSource")).toBeHidden();
    });
  }

  test("production mode with no nrfutil to adopt shows the engineer notice and no picker", async ({ page }) => {
    await gotoApp(page, {
      toolReady: false,
      deviceReady: false,
      toolBlocked: true,
      toolMessage: "找不到 nrfutil，請聯絡工程人員",
      command: "",
    });

    await expect(page.locator("#toolMessage")).toHaveText("找不到 nrfutil，請聯絡工程人員");
    await expect(page.locator("#toolContact")).toBeVisible();
    await expect(page.locator("#toolContact")).toHaveText("找不到 nrfutil，請聯絡工程人員");
    await expect(page.locator("#toolSource")).toBeHidden();
    await expect(page.locator('label[for="toolFile"]')).toBeHidden();
  });

  test("production mode with a ready tool shows neither the picker nor the engineer notice", async ({ page }) => {
    await gotoApp(page);

    await expect(page.locator('label[for="toolFile"]')).toBeHidden();
    await expect(page.locator("#toolContact")).toBeHidden();
    await expect(page.locator("#devBanner")).toBeHidden();
  });

  test("developer mode shows the red banner and the tool picker", async ({ page }) => {
    await gotoApp(page, { devMode: true, toolReady: false });

    const banner = page.locator("#devBanner");
    await expect(banner).toBeVisible();
    await expect(banner).toHaveText("開發者模式：非生產設定");
    await expect(banner).toHaveCSS("background-color", "rgb(196, 33, 33)");
    const box = await banner.boundingBox();
    expect(box && box.y).toBe(0);
    await expect(page.locator('label[for="toolFile"]')).toBeVisible();
    await expect(page.locator("#toolContact")).toBeHidden();
  });

  test("an ignored NRFUTIL_PATH is shown once in the log", async ({ page }) => {
    const state = await gotoApp(page, { toolWarnings: ["已忽略 NRFUTIL_PATH（需 -dev）"] });

    const warning = page.locator(".log-line.error", { hasText: "已忽略 NRFUTIL_PATH（需 -dev）" });
    await expect(warning).toHaveCount(1);
    state.leftCount = 1;
    await expect(page.locator("#leftCount")).toHaveText("1", { timeout: 10_000 });
    await expect(warning).toHaveCount(1);
  });
});
