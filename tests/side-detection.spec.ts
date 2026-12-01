import { test, expect, Page, Route } from "@playwright/test";
import {
  gotoApp,
  defaultState,
  ndjson,
  firmwareFile,
  makeGate,
  detectProjectState,
  InspectResult,
  AppState,
  FLASH_ROUTE,
  INSPECT_ROUTE,
} from "./helpers";

// Side detection: after a .hex is picked, the UI asks /api/inspect for L or R
// when the selected project has sideDetection=true, then selects and locks the
// side. Mirrors inspectSide() in cmd/nrf-factory/web/index.html.

const station = (page: Page, side: "L" | "R") => page.locator(`.station[data-side="${side}"]`);
const tab = (page: Page, id: string) => page.locator(`#projectTabs .project-tab[data-project="${id}"]`);

function formField(body: string | null, name: string): string | null {
  const match = new RegExp(`name="${name}"\\r\\n\\r\\n([^\\r]*)\\r\\n`).exec(body || "");
  return match ? match[1] : null;
}

function uploadedName(body: string | null): string | null {
  const match = /name="firmware"; filename="([^"]*)"/.exec(body || "");
  return match ? match[1] : null;
}

const DETECTED_L: InspectResult = { status: "detected", side: "L", message: "韌體判定為 L 側" };
const DETECTED_R: InspectResult = { status: "detected", side: "R", message: "韌體判定為 R 側" };

const ONE_DETECT_PROJECT = (): Partial<AppState> => ({
  projects: [detectProjectState("proj-a", "專案甲", true)],
});

// Answer /api/inspect by uploaded file name; a missing entry answers 500.
async function routeInspect(
  page: Page,
  results: Record<string, InspectResult>,
  bodies: (string | null)[] = [],
  hold?: (name: string | null) => Promise<void> | undefined,
) {
  await page.route(INSPECT_ROUTE, async (route: Route) => {
    const body = route.request().postData();
    bodies.push(body);
    const name = uploadedName(body);
    const wait = hold ? hold(name) : undefined;
    if (wait) await wait;
    const result = name ? results[name] : undefined;
    if (!result) {
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "boom" }) });
      return;
    }
    await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(result) });
  });
}

async function routeFlashSuccess(page: Page, bodies: (string | null)[], gate?: Promise<void>) {
  await page.route(FLASH_ROUTE, async (route) => {
    bodies.push(route.request().postData());
    if (gate) await gate;
    await route.fulfill({
      status: 200,
      contentType: "application/x-ndjson; charset=utf-8",
      body: ndjson([
        { level: "success", message: "燒錄成功", done: true, success: true, state: defaultState(ONE_DETECT_PROJECT()) },
      ]),
    });
  });
}

test.describe("side detection", () => {
  test("sideDetection false or absent: picking a file sends no inspect request", async ({ page }) => {
    await gotoApp(page, {
      projects: [detectProjectState("proj-a", "專案甲", false), detectProjectState("proj-b", "專案乙")],
    });
    const bodies: (string | null)[] = [];
    await routeInspect(page, { "a.hex": DETECTED_R }, bodies);

    await page.setInputFiles("#firmware", firmwareFile("a.hex"));
    await expect(page.locator("#flashButton")).toBeEnabled();
    await tab(page, "proj-b").click();
    await page.setInputFiles("#firmware", firmwareFile("a.hex"));
    await expect(page.locator("#flashButton")).toBeEnabled();
    await expect(page.locator("#fileHint")).toHaveText(/KB · 僅本次作業/);
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(station(page, "L")).toHaveAttribute("aria-pressed", "true");
    expect(bodies).toHaveLength(0);
  });

  test("sideDetection true: picking a file sends the file and the project id", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    const bodies: (string | null)[] = [];
    await routeInspect(page, { "a.hex": DETECTED_L }, bodies);

    await page.setInputFiles("#firmware", firmwareFile("a.hex"));
    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 L 側");
    expect(bodies).toHaveLength(1);
    expect(uploadedName(bodies[0])).toBe("a.hex");
    expect(formField(bodies[0], "project")).toBe("proj-a");
  });

  test("detected R selects R, locks L, logs, and flashes side R", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    await routeInspect(page, { "right.hex": DETECTED_R });

    await page.setInputFiles("#firmware", firmwareFile("right.hex"));

    await expect(station(page, "R")).toHaveAttribute("aria-pressed", "true");
    await expect(station(page, "R")).toHaveClass(/active/);
    await expect(station(page, "L")).toHaveAttribute("aria-pressed", "false");
    await expect(station(page, "L")).toBeDisabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 R 側");
    const line = page.locator(".log-line", { hasText: "right.hex：韌體判定為 R 側" });
    await expect(line).toHaveCount(1);
    await expect(line).toHaveClass(/info/);
    await expect(line).not.toHaveClass(/error/);
    await expect(page.locator("#flashButton")).toBeEnabled();
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 R");

    const flashBodies: (string | null)[] = [];
    await routeFlashSuccess(page, flashBodies);
    await page.locator("#flashButton").click();
    await expect(page.locator(".log-line", { hasText: "燒錄成功" })).toHaveCount(1);
    expect(formField(flashBodies[0], "side")).toBe("R");
    expect(formField(flashBodies[0], "project")).toBe("proj-a");
  });

  for (const status of ["unknown", "conflict"] as const) {
    test(`${status} blocks flashing until a detectable file is picked`, async ({ page }) => {
      await gotoApp(page, ONE_DETECT_PROJECT());
      const message = status === "unknown" ? "無法判定韌體側別" : "韌體同時符合 L 與 R";
      await routeInspect(page, {
        "bad.hex": { status, side: "", message },
        "left.hex": DETECTED_L,
      });

      await page.setInputFiles("#firmware", firmwareFile("bad.hex"));
      const line = page.locator(".log-line", { hasText: `bad.hex：${message}` });
      await expect(line).toHaveCount(1);
      await expect(line).toHaveClass(/error/);
      await expect(page.locator("#fileHint")).toHaveText(message);
      await expect(page.locator("#flashButton")).toBeDisabled();
      await expect(station(page, "L")).toBeEnabled();
      await expect(station(page, "R")).toBeEnabled();
      await station(page, "R").click();
      await expect(page.locator("#flashButton")).toBeDisabled();

      await page.setInputFiles("#firmware", firmwareFile("left.hex"));
      await expect(page.locator("#fileHint")).toHaveText("韌體判定為 L 側");
      await expect(page.locator("#flashButton")).toBeEnabled();
      await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");
      await expect(station(page, "L")).toHaveAttribute("aria-pressed", "true");
      await expect(station(page, "R")).toBeDisabled();
    });
  }

  test("inspect HTTP 500 falls back to manual side selection", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    const bodies: (string | null)[] = [];
    await routeInspect(page, {}, bodies);

    await page.setInputFiles("#firmware", firmwareFile("any.hex"));
    await expect(page.locator("#fileHint")).toHaveText(/KB · 僅本次作業/);
    expect(bodies).toHaveLength(1);
    await expect(page.locator(".log-line.error")).toHaveCount(0);
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(page.locator("#flashButton")).toBeEnabled();

    await station(page, "R").click();
    const flashBodies: (string | null)[] = [];
    await routeFlashSuccess(page, flashBodies);
    await page.locator("#flashButton").click();
    await expect(page.locator(".log-line", { hasText: "燒錄成功" })).toHaveCount(1);
    expect(formField(flashBodies[0], "side")).toBe("R");
  });

  test("flash stays disabled while inspection is in flight", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    const gate = makeGate();
    await routeInspect(page, { "slow.hex": DETECTED_L }, [], () => gate.opened);

    await page.setInputFiles("#firmware", firmwareFile("slow.hex"));
    await expect(page.locator("#fileHint")).toHaveText("判定側別中…");
    await expect(page.locator("#flashButton")).toBeDisabled();

    gate.open();
    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 L 側");
    await expect(page.locator("#flashButton")).toBeEnabled();
  });

  test("switching projects releases the side lock", async ({ page }) => {
    await gotoApp(page, {
      projects: [detectProjectState("proj-a", "專案甲", true), detectProjectState("proj-b", "專案乙", true)],
    });
    await routeInspect(page, { "right.hex": DETECTED_R });

    await page.setInputFiles("#firmware", firmwareFile("right.hex"));
    await expect(station(page, "L")).toBeDisabled();

    await tab(page, "proj-b").click();
    await expect(page.locator("#fileName")).toHaveText("選擇 .hex 韌體");
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(page.locator("#flashButton")).toBeDisabled();
  });

  test("a slower stale response does not override the newer result", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    const gate = makeGate();
    await routeInspect(page, { "old.hex": DETECTED_R, "new.hex": DETECTED_L }, [], (name) =>
      name === "old.hex" ? gate.opened : undefined,
    );

    await page.setInputFiles("#firmware", firmwareFile("old.hex"));
    await expect(page.locator("#fileHint")).toHaveText("判定側別中…");
    await page.setInputFiles("#firmware", firmwareFile("new.hex"));
    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 L 側");

    const staleDone = page.waitForResponse(
      (response) => response.url().endsWith("/api/inspect") && response.request().postData()!.includes('filename="old.hex"'),
    );
    gate.open();
    await staleDone;
    await page.evaluate(() => new Promise((resolve) => setTimeout(resolve, 100)));

    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 L 側");
    await expect(station(page, "L")).toHaveAttribute("aria-pressed", "true");
    await expect(station(page, "R")).toBeDisabled();
    await expect(page.locator(".log-line", { hasText: "old.hex：" })).toHaveCount(0);
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");
  });

  test("the locked side stays disabled after a flash finishes", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    await routeInspect(page, { "right.hex": DETECTED_R });
    await page.setInputFiles("#firmware", firmwareFile("right.hex"));
    await expect(station(page, "L")).toBeDisabled();

    const gate = makeGate();
    await routeFlashSuccess(page, [], gate.opened);
    await page.locator("#flashButton").click();
    await expect(page.locator("body")).toHaveClass(/busy/);
    await expect(station(page, "L")).toBeDisabled();
    await expect(station(page, "R")).toBeDisabled();

    gate.open();
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(station(page, "R")).toBeEnabled();
    await expect(station(page, "L")).toBeDisabled();
    await expect(station(page, "R")).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#flashButton")).toBeEnabled();
  });
});
