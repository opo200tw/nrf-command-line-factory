import { test, expect, Page } from "@playwright/test";
import {
  gotoApp,
  defaultState,
  ndjson,
  firmwareFile,
  projectState,
  ApiEvent,
  FLASH_ROUTE,
  INSTALL_ROUTE,
} from "./helpers";

const NDJSON = "application/x-ndjson; charset=utf-8";

function streamFlash(page: Page, body: string) {
  return page.route(FLASH_ROUTE, (route) => route.fulfill({ status: 200, contentType: NDJSON, body }));
}

async function expectIdle(page: Page, side = "L") {
  await expect(page.locator("body")).not.toHaveClass(/busy/);
  await expect(page.locator("#flashButton")).toBeEnabled();
  await expect(page.locator("#flashButton")).toHaveText(`開始燒錄 ${side}`);
  await expect(page.locator("#firmware")).toBeEnabled();
  await expect(page.locator("#resetButton")).toBeEnabled();
  await expect(page.locator("#detectButton")).toBeEnabled();
  await expect(page.locator('.station[data-side="L"]')).toBeEnabled();
  await expect(page.locator('.station[data-side="R"]')).toBeEnabled();
}

test.describe("flash stream errors", () => {
  const probeFailures: { title: string; message: string; trace: ApiEvent[] }[] = [
    {
      title: "no J-Link",
      message: "燒錄失敗：找不到 J-Link",
      trace: [{ level: "info", message: "找不到 J-Link，等待重新列舉…" }],
    },
    {
      title: "multiple J-Links",
      message: "燒錄失敗：找到多個 J-Link，請只保留一個：000111222333, 000444555666",
      trace: [],
    },
  ];

  for (const { title, message, trace } of probeFailures) {
    test(`${title}: trace shows the error, counters stay, controls unlock`, async ({ page }) => {
      const state = await gotoApp(page, { leftCount: 3, rightCount: 7 });
      await page.setInputFiles("#firmware", firmwareFile("LEFT.hex"));
      await streamFlash(
        page,
        ndjson([
          { level: "info", message: "L 側：準備燒錄 LEFT.hex" },
          ...trace,
          { level: "error", message, done: true, success: false, state: { ...state } },
        ]),
      );

      await page.locator("#flashButton").click();

      const last = page.locator("#terminal .log-line").last();
      await expect(last).toHaveText(message);
      await expect(last).toHaveClass(/error/);
      await expect(page.locator("#terminal")).toContainText("L 側：準備燒錄 LEFT.hex");
      for (const line of trace) await expect(page.locator("#terminal")).toContainText(line.message);
      await expect(page.locator("#leftCount")).toHaveText("3");
      await expect(page.locator("#rightCount")).toHaveText("7");
      await expect(page.locator("#toolStatus")).toHaveClass(/ready/);
      await expectIdle(page);
    });
  }

  test("flash timeout message is shown as an error and the UI unlocks", async ({ page }) => {
    const state = await gotoApp(page, { rightCount: 2 });
    await page.locator('.station[data-side="R"]').click();
    await page.setInputFiles("#firmware", firmwareFile("RIGHT.hex"));
    await streamFlash(
      page,
      ndjson([
        { level: "info", message: "R 側：準備燒錄 RIGHT.hex" },
        { level: "info", message: "J-Link 000680123456" },
        { level: "error", message: "燒錄逾時，已停止 nrfutil", done: true, success: false, state: { ...state } },
      ]),
    );

    await page.locator("#flashButton").click();

    await expect(page.locator("#terminal .log-line").last()).toHaveText("燒錄逾時，已停止 nrfutil");
    await expect(page.locator(".log-line", { hasText: "燒錄逾時" })).toHaveClass(/error/);
    await expect(page.locator("#rightCount")).toHaveText("2");
    await expectIdle(page, "R");
  });

  test("install timeout message is shown as an error and install stays available", async ({ page }) => {
    const missing = {
      toolReady: false,
      deviceReady: false,
      toolMessage: "缺少 nrfutil device command；請執行 nrfutil install device=2.19.4",
    };
    await gotoApp(page, missing);
    await page.route(INSTALL_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: NDJSON,
        body: ndjson([
          { level: "info", message: "安裝 nrfutil device 命令（2.19.4）…" },
          { level: "error", message: "安裝逾時", done: true, success: false, state: defaultState(missing) },
        ]),
      }),
    );

    await page.locator("#installButton").click();

    await expect(page.locator("#terminal .log-line").last()).toHaveText("安裝逾時");
    await expect(page.locator("#terminal .log-line").last()).toHaveClass(/error/);
    await expect(page.locator("#toolStatus")).not.toHaveClass(/ready/);
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(page.locator("#installButton")).toBeEnabled();
    await expect(page.locator("#installButton")).toHaveText("安裝 device 命令");
  });

  test("stream that ends without a done event does not leave the UI busy", async ({ page }) => {
    await gotoApp(page, { leftCount: 1 });
    await page.setInputFiles("#firmware", firmwareFile());
    await streamFlash(
      page,
      ndjson([
        { level: "info", message: "L 側：準備燒錄 firmware.hex" },
        { level: "info", message: "J-Link 000680123456" },
      ]),
    );

    await page.locator("#flashButton").click();

    await expect(page.locator("#terminal")).toContainText("J-Link 000680123456");
    await expect(page.locator("#leftCount")).toHaveText("1");
    await expectIdle(page);
  });

  test("stream that ends without a done event tells the operator the result is unknown", async ({ page }) => {
    await gotoApp(page, { leftCount: 4, rightCount: 6 });
    await page.setInputFiles("#firmware", firmwareFile());
    await streamFlash(page, ndjson([{ level: "info", message: "L 側：準備燒錄 firmware.hex" }]));

    await page.locator("#flashButton").click();

    const last = page.locator("#terminal .log-line").last();
    await expect(last).toContainText("燒錄結果不明");
    await expect(last).toHaveClass(/error/);
    await expect(page.locator(".log-line", { hasText: "燒錄結果不明" })).toHaveCount(1);
    await expect(page.locator("#leftCount")).toHaveText("4");
    await expect(page.locator("#rightCount")).toHaveText("6");
    await expectIdle(page);
  });

  test("a result-unknown flash whose backend is still busy unlocks once the backend finishes", async ({ page }) => {
    const state = await gotoApp(page);
    await page.setInputFiles("#firmware", firmwareFile());
    await streamFlash(page, ndjson([{ level: "info", message: "L 側：準備燒錄 firmware.hex" }]));
    page.on("request", (request) => {
      if (request.url().endsWith("/api/flash")) state.busy = true;
    });

    await page.locator("#flashButton").click();

    await expect(page.locator(".log-line", { hasText: "燒錄結果不明" })).toHaveCount(1);
    await expect(page.locator("body")).toHaveClass(/busy/);

    state.busy = false;
    state.leftCount = 1;
    await expect(page.locator("body")).not.toHaveClass(/busy/, { timeout: 8000 });
    await expect(page.locator("#leftCount")).toHaveText("1");
    await expect(page.locator("#flashButton")).toBeEnabled();
  });

  test("a page opened while the backend is busy unlocks once the backend finishes", async ({ page }) => {
    const state = await gotoApp(page, { busy: true });
    await expect(page.locator("body")).toHaveClass(/busy/);

    state.busy = false;
    await expect(page.locator("body")).not.toHaveClass(/busy/, { timeout: 8000 });
  });

  test("a connection that drops mid-stream reports an error and leaves the counters alone", async ({ page }) => {
    const pageErrors: Error[] = [];
    page.on("pageerror", (error) => pageErrors.push(error));
    // route.fulfill can only end a body cleanly, so the drop is staged in the
    // page: one full line and half of the next, then the read rejects.
    await page.addInitScript(() => {
      const realFetch = window.fetch.bind(window);
      window.fetch = (input, init) => {
        const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
        if (!url.endsWith("/api/flash")) return realFetch(input, init);
        const chunk = new TextEncoder().encode(
          JSON.stringify({ level: "info", message: "L 側：準備燒錄 firmware.hex" }) + '\n{"level":"info","mes',
        );
        let pulls = 0;
        const body = new ReadableStream<Uint8Array>({
          pull(controller) {
            pulls += 1;
            if (pulls === 1) controller.enqueue(chunk);
            else controller.error(new TypeError("network error"));
          },
        });
        return Promise.resolve(
          new Response(body, { status: 200, headers: { "Content-Type": "application/x-ndjson; charset=utf-8" } }),
        );
      };
    });
    await gotoApp(page, { leftCount: 2, rightCount: 5 });
    await page.setInputFiles("#firmware", firmwareFile());

    await page.locator("#flashButton").click();

    await expect(page.locator("#terminal")).toContainText("L 側：準備燒錄 firmware.hex");
    await expect(page.locator("#terminal .log-line.error")).toHaveCount(1);
    await expect(page.locator("#terminal .log-line.error")).toContainText("燒錄結果不明：讀取燒錄軌跡時發生錯誤");
    await expect(page.locator("#terminal .log-line.error")).toContainText("network error");
    await expect(page.locator("#terminal")).not.toContainText('"mes');
    await expect(page.locator("#leftCount")).toHaveText("2");
    await expect(page.locator("#rightCount")).toHaveText("5");
    await expect(page.locator("#toolStatus")).toHaveClass(/ready/);
    await expectIdle(page);
    expect(pageErrors).toEqual([]);
  });

  test("a connection reset after the final result adds no result-unknown line", async ({ page }) => {
    const pageErrors: Error[] = [];
    page.on("pageerror", (error) => pageErrors.push(error));
    await page.addInitScript(() => {
      const realFetch = window.fetch.bind(window);
      window.fetch = (input, init) => {
        const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
        if (!url.endsWith("/api/flash")) return realFetch(input, init);
        const chunk = new TextEncoder().encode(
          JSON.stringify({ level: "info", message: "L 側：準備燒錄 firmware.hex" }) +
            "\n" +
            JSON.stringify({
              level: "error",
              message: "程式即將被系統結束，這一筆燒錄的結果未確認：nrfutil 可能仍在寫入，請重新啟動程式後重新燒錄這一片確認",
              done: true,
            }) +
            "\n",
        );
        let pulls = 0;
        const body = new ReadableStream<Uint8Array>({
          pull(controller) {
            pulls += 1;
            if (pulls === 1) controller.enqueue(chunk);
            else controller.error(new TypeError("network error"));
          },
        });
        return Promise.resolve(
          new Response(body, { status: 200, headers: { "Content-Type": "application/x-ndjson; charset=utf-8" } }),
        );
      };
    });
    await gotoApp(page, { leftCount: 2, rightCount: 5 });
    await page.setInputFiles("#firmware", firmwareFile());

    await page.locator("#flashButton").click();

    await expect(page.locator("#terminal .log-line.error")).toHaveCount(1);
    await expect(page.locator("#terminal .log-line.error")).toContainText("結果未確認");
    await expectIdle(page);
    await expect(page.locator(".log-line", { hasText: "燒錄結果不明" })).toHaveCount(0);
    await expect(page.locator("#leftCount")).toHaveText("2");
    expect(pageErrors).toEqual([]);
  });

  test("an unparsable stream line is reported without breaking the page", async ({ page }) => {
    const pageErrors: Error[] = [];
    page.on("pageerror", (error) => pageErrors.push(error));
    await gotoApp(page);
    await page.setInputFiles("#firmware", firmwareFile());
    await streamFlash(
      page,
      [
        JSON.stringify({ level: "info", message: "L 側：準備燒錄 firmware.hex" }),
        "{not json",
        JSON.stringify({ level: "error", message: "燒錄失敗：找不到 J-Link", done: true, success: false, state: defaultState() }),
        "",
      ].join("\n"),
    );

    await page.locator("#flashButton").click();

    await expect(page.locator("#terminal")).toContainText("L 側：準備燒錄 firmware.hex");
    await expect(page.locator("#terminal .log-line.error")).toHaveCount(1);
    await expect(page.locator("#terminal .log-line.error")).toContainText("燒錄結果不明：讀取燒錄軌跡時發生錯誤");
    await expect(page.locator("#terminal .log-line.error")).toContainText("JSON");
    await expect(page.locator("#toolStatus")).toHaveClass(/ready/);
    await expect(page.locator("#leftCount")).toHaveText("0");
    await expectIdle(page);
    expect(pageErrors).toEqual([]);
  });

  test("a firmware file without the .hex extension is blocked before any flash request", async ({ page }) => {
    await gotoApp(page, { projects: [projectState("proj-a", "專案甲", 0, 0, { versionDetection: true })] });
    const apiRequests: string[] = [];
    page.on("request", (request) => {
      if (/\/api\/(flash|inspect)$/.test(request.url())) apiRequests.push(request.url());
    });
    await page.route(FLASH_ROUTE, (route) =>
      route.fulfill({ status: 400, contentType: "application/json", body: JSON.stringify({ error: "第一版只支援 .hex 韌體" }) }),
    );

    await page.setInputFiles("#firmware", firmwareFile("firmware.bin"));

    const flashButton = page.locator("#flashButton");
    await expect(flashButton).toBeDisabled();
    await expect(page.locator("#fileHint")).toHaveText("只支援 .hex 韌體，請重新選擇");
    const line = page.locator(".log-line", { hasText: "只支援 .hex 韌體，請重新選擇" });
    await expect(line).toHaveCount(1);
    await expect(line).toHaveClass(/error/);
    await expect(page.locator('.station[data-side="L"]')).toBeEnabled();
    await expect(page.locator('.station[data-side="R"]')).toBeEnabled();

    const lockedByClick = await page.evaluate(() => {
      const button = document.querySelector<HTMLButtonElement>("#flashButton")!;
      button.disabled = false;
      button.click();
      return document.body.classList.contains("busy");
    });
    expect(lockedByClick).toBe(false);

    expect(apiRequests).toEqual([]);
  });

  test("picking a .hex file after a rejected .bin restores normal flashing", async ({ page }) => {
    await gotoApp(page);
    await page.route(FLASH_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: NDJSON,
        body: ndjson([
          { level: "success", message: "L 側燒錄成功", done: true, success: true, state: defaultState({ leftCount: 1 }) },
        ]),
      }),
    );

    await page.setInputFiles("#firmware", firmwareFile("firmware.bin"));
    await expect(page.locator("#flashButton")).toBeDisabled();

    await page.setInputFiles("#firmware", firmwareFile("firmware.HEX"));
    await expect(page.locator("#flashButton")).toBeEnabled();
    await expect(page.locator("#fileHint")).toHaveText(/KB · 僅本次作業/);

    await page.locator("#flashButton").click();

    await expect(page.locator("#terminal .log-line").last()).toHaveText("L 側燒錄成功");
    await expect(page.locator("#leftCount")).toHaveText("1");
    await expectIdle(page);
  });
});
