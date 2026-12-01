import { test, expect, Page, Route } from "@playwright/test";
import {
  gotoApp,
  defaultState,
  ndjson,
  firmwareFile,
  makeGate,
  projectState,
  InspectResult,
  AppState,
  FLASH_ROUTE,
  INSPECT_ROUTE,
} from "./helpers";

const station = (page: Page, side: "L" | "R") => page.locator(`.station[data-side="${side}"]`);
const SIZE_HINT = "1 KB · 僅本次作業";

function uploadedName(body: string | null): string | null {
  const match = /name="firmware"; filename="([^"]*)"/.exec(body || "");
  return match ? match[1] : null;
}

const VERSION_ONLY = (): Partial<AppState> => ({
  projects: [projectState("proj-v", "專案丙", 0, 0, { sideDetection: false, versionDetection: true })],
});

const SIDE_AND_VERSION = (): Partial<AppState> => ({
  projects: [projectState("proj-b", "兩者專案", 0, 0, { sideDetection: true, versionDetection: true })],
});

const DISABLED_SIDE = { status: "disabled", side: "", message: "" } as const;

async function routeInspect(
  page: Page,
  results: Record<string, InspectResult>,
  bodies: (string | null)[] = [],
  hold?: Promise<void>,
) {
  await page.route(INSPECT_ROUTE, async (route: Route) => {
    const body = route.request().postData();
    bodies.push(body);
    if (hold) await hold;
    const name = uploadedName(body);
    const result = name ? results[name] : undefined;
    if (!result) {
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "boom" }) });
      return;
    }
    await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(result) });
  });
}

async function routeFlashSuccess(page: Page, bodies: (string | null)[]) {
  await page.route(FLASH_ROUTE, async (route) => {
    bodies.push(route.request().postData());
    await route.fulfill({
      status: 200,
      contentType: "application/x-ndjson; charset=utf-8",
      body: ndjson([{ level: "success", message: "燒錄成功", done: true, success: true, state: defaultState() }]),
    });
  });
}

test.describe("version detection", () => {
  test("versionDetection alone sends an inspect request", async ({ page }) => {
    await gotoApp(page, VERSION_ONLY());
    const bodies: (string | null)[] = [];
    await routeInspect(page, { "a.hex": { ...DISABLED_SIDE, versionStatus: "detected", version: "1.2.3" } }, bodies);

    await page.setInputFiles("#firmware", firmwareFile("a.hex"));
    await expect(page.locator("#fileHint")).toHaveText(`${SIZE_HINT} · 版本 1.2.3`);
    expect(bodies).toHaveLength(1);
    expect(uploadedName(bodies[0])).toBe("a.hex");
  });

  test("detected version shows in the hint and the log without locking anything", async ({ page }) => {
    await gotoApp(page, VERSION_ONLY());
    await routeInspect(page, { "a.hex": { ...DISABLED_SIDE, versionStatus: "detected", version: "1.2.3" } });

    await page.setInputFiles("#firmware", firmwareFile("a.hex"));
    await expect(page.locator("#fileHint")).toHaveText(`${SIZE_HINT} · 版本 1.2.3`);
    const line = page.locator(".log-line", { hasText: "a.hex：韌體版本 1.2.3" });
    await expect(line).toHaveCount(1);
    await expect(line).toHaveClass(/info/);
    await expect(line).not.toHaveClass(/error/);
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(page.locator("#flashButton")).toBeEnabled();
  });

  for (const versionStatus of ["unknown", "conflict"] as const) {
    test(`${versionStatus} version shows a notice and still allows flashing`, async ({ page }) => {
      await gotoApp(page, VERSION_ONLY());
      await routeInspect(page, { "b.hex": { ...DISABLED_SIDE, versionStatus, version: "" } });

      await page.setInputFiles("#firmware", firmwareFile("b.hex"));
      await expect(page.locator("#fileHint")).toHaveText(`${SIZE_HINT} · 讀不到版本`);
      const line = page.locator(".log-line", { hasText: "b.hex：讀不到韌體版本" });
      await expect(line).toHaveCount(1);
      await expect(line).toHaveClass(/info/);
      await expect(line).not.toHaveClass(/error/);
      await expect(station(page, "L")).toBeEnabled();
      await expect(station(page, "R")).toBeEnabled();
      await expect(page.locator("#flashButton")).toBeEnabled();

      const flashBodies: (string | null)[] = [];
      await routeFlashSuccess(page, flashBodies);
      await page.locator("#flashButton").click();
      await expect(page.locator(".log-line", { hasText: "燒錄成功" })).toHaveCount(1);
      expect(flashBodies).toHaveLength(1);
    });
  }

  test("side and version both show and the side lock is unchanged", async ({ page }) => {
    await gotoApp(page, SIDE_AND_VERSION());
    await routeInspect(page, {
      "right.hex": { status: "detected", side: "R", message: "韌體判定為 R 側", versionStatus: "detected", version: "1.2.3" },
      "odd.hex": { status: "unknown", side: "", message: "韌體內容不符合此專案的側別規則", versionStatus: "detected", version: "1.2.3" },
    });

    await page.setInputFiles("#firmware", firmwareFile("right.hex"));
    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 R 側 · 版本 1.2.3");
    await expect(station(page, "R")).toHaveAttribute("aria-pressed", "true");
    await expect(station(page, "L")).toBeDisabled();
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 R");
    await expect(page.locator("#flashButton")).toBeEnabled();
    const lines = page.locator(".log-line", { hasText: "right.hex：" });
    await expect(lines).toHaveText(["right.hex：韌體判定為 R 側", "right.hex：韌體版本 1.2.3"]);

    await page.setInputFiles("#firmware", firmwareFile("odd.hex"));
    await expect(page.locator("#fileHint")).toHaveText("韌體內容不符合此專案的側別規則 · 版本 1.2.3");
    await expect(page.locator(".log-line.error", { hasText: "odd.hex：韌體內容不符合此專案的側別規則" })).toHaveCount(1);
    await expect(page.locator(".log-line", { hasText: "odd.hex：韌體版本 1.2.3" })).toHaveCount(1);
    await expect(page.locator("#flashButton")).toBeDisabled();
  });

  test("no version information without a usable versionStatus", async ({ page }) => {
    await gotoApp(page, VERSION_ONLY());
    await routeInspect(page, {
      "absent.hex": { ...DISABLED_SIDE },
      "disabled.hex": { ...DISABLED_SIDE, versionStatus: "disabled", version: "" },
      "invalid.hex": { ...DISABLED_SIDE, versionStatus: "invalid", version: "" },
    });

    for (const name of ["absent.hex", "disabled.hex", "invalid.hex"]) {
      const done = page.waitForResponse((response) => response.url().endsWith("/api/inspect"));
      await page.setInputFiles("#firmware", firmwareFile(name));
      await done;
      await page.evaluate(() => new Promise((resolve) => setTimeout(resolve, 100)));
      await expect(page.locator("#fileHint")).toHaveText(SIZE_HINT);
      await expect(page.locator("#flashButton")).toBeEnabled();
    }
    await expect(page.locator(".log-line", { hasText: "版本" })).toHaveCount(0);
  });

  test("timeout version shows its own notice and still allows flashing", async ({ page }) => {
    await gotoApp(page, VERSION_ONLY());
    await routeInspect(page, { "slow.hex": { ...DISABLED_SIDE, versionStatus: "timeout", version: "" } });

    await page.setInputFiles("#firmware", firmwareFile("slow.hex"));
    await expect(page.locator("#fileHint")).toHaveText(`${SIZE_HINT} · 版本判定逾時`);
    const line = page.locator(".log-line", { hasText: "slow.hex：韌體版本判定逾時（樣式過慢），不影響燒錄" });
    await expect(line).toHaveCount(1);
    await expect(line).toHaveClass(/info/);
    await expect(line).not.toHaveClass(/error/);
    await expect(page.locator(".log-line", { hasText: "讀不到" })).toHaveCount(0);
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(page.locator("#flashButton")).toBeEnabled();

    const flashBodies: (string | null)[] = [];
    await routeFlashSuccess(page, flashBodies);
    await page.locator("#flashButton").click();
    await expect(page.locator(".log-line", { hasText: "燒錄成功" })).toHaveCount(1);
    expect(flashBodies).toHaveLength(1);
  });

  test("a failed inspect on a version-only project shows the unknown-version notice", async ({ page }) => {
    await gotoApp(page, VERSION_ONLY());
    await routeInspect(page, {});

    const done = page.waitForResponse((response) => response.url().endsWith("/api/inspect"));
    await page.setInputFiles("#firmware", firmwareFile("failed.hex"));
    await done;
    await expect(page.locator("#fileHint")).toHaveText(`${SIZE_HINT} · 讀不到版本`);
    await expect(page.locator(".log-line", { hasText: "無法判定側別" })).toHaveCount(0);
    await expect(page.locator("#flashButton")).toBeEnabled();
  });

  test("a failed inspect on a project with side rules keeps the side notice only", async ({ page }) => {
    await gotoApp(page, SIDE_AND_VERSION());
    await routeInspect(page, {});

    await page.setInputFiles("#firmware", firmwareFile("failed.hex"));
    await expect(page.locator("#fileHint")).toHaveText(`${SIZE_HINT} · 無法判定側別，燒錄時仍會檢查`);
  });

  test("a version-only project can flash before inspect answers", async ({ page }) => {
    await gotoApp(page, VERSION_ONLY());
    const inspectGate = makeGate();
    await routeInspect(page, { "slow.hex": { ...DISABLED_SIDE, versionStatus: "detected", version: "1.2.3" } }, [], inspectGate.opened);

    await page.setInputFiles("#firmware", firmwareFile("slow.hex"));
    await expect(page.locator("#fileHint")).toHaveText(SIZE_HINT);
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(page.locator("#flashButton")).toBeEnabled();
    inspectGate.open();
  });

  test("an inspect answer that arrives after the flash started changes nothing", async ({ page }) => {
    await gotoApp(page, VERSION_ONLY());
    const inspectGate = makeGate();
    await routeInspect(page, { "late.hex": { ...DISABLED_SIDE, versionStatus: "detected", version: "1.2.3" } }, [], inspectGate.opened);
    const flashGate = makeGate();
    await page.route(FLASH_ROUTE, async (route) => {
      await flashGate.opened;
      await route.fulfill({
        status: 200,
        contentType: "application/x-ndjson; charset=utf-8",
        body: ndjson([
          { level: "info", message: "韌體版本 1.2.3" },
          { level: "success", message: "燒錄成功", done: true, success: true, state: defaultState(VERSION_ONLY()) },
        ]),
      });
    });

    await page.setInputFiles("#firmware", firmwareFile("late.hex"));
    await expect(page.locator("#flashButton")).toBeEnabled();
    await page.locator("#flashButton").click();
    await expect(page.locator("body")).toHaveClass(/busy/);

    const inspectDone = page.waitForResponse((response) => response.url().endsWith("/api/inspect"));
    inspectGate.open();
    await inspectDone;
    await page.evaluate(() => new Promise((resolve) => setTimeout(resolve, 100)));
    await expect(page.locator("#fileHint")).toHaveText(SIZE_HINT);
    await expect(page.locator(".log-line", { hasText: "late.hex：" })).toHaveCount(0);

    flashGate.open();
    await expect(page.locator(".log-line", { hasText: "燒錄成功" })).toHaveCount(1);
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(page.locator("#fileHint")).toHaveText(SIZE_HINT);
    await expect(page.locator(".log-line", { hasText: "late.hex：" })).toHaveCount(0);
    await expect(page.locator(".log-line", { hasText: "韌體版本 1.2.3" })).toHaveCount(1);
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
  });
});
