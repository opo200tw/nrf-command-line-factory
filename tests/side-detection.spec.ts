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
  RESET_ROUTE,
  DETECT_ROUTE,
} from "./helpers";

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

// A reset round trip starts only after the test has seen an earlier response
// arrive, so once its log line shows, the page has handled that response too.
async function settle(page: Page, state: Partial<AppState>) {
  const lines = page.locator(".log-line", { hasText: "L/R 成功計數已清除" });
  const before = await lines.count();
  await page.route(
    RESET_ROUTE,
    (route) =>
      route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(defaultState(state)) }),
    { times: 1 },
  );
  await page.locator("#resetButton").click();
  await expect(lines).toHaveCount(before + 1);
}

function inspectDone(page: Page, name: string) {
  return page.waitForResponse(
    (response) => response.url().endsWith("/api/inspect") && response.request().postData()!.includes(`filename="${name}"`),
  );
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

  const blockedMessages = {
    unknown: "無法判定韌體側別",
    conflict: "韌體同時符合 L 與 R",
    invalid: "韌體不是有效的 Intel HEX",
  } as const;
  for (const status of ["unknown", "conflict", "invalid"] as const) {
    test(`${status} blocks flashing and both sides until a detectable file is picked`, async ({ page }) => {
      await gotoApp(page, ONE_DETECT_PROJECT());
      const message = blockedMessages[status];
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
      await expect(station(page, "L")).toBeDisabled();
      await expect(station(page, "R")).toBeDisabled();

      await page.setInputFiles("#firmware", firmwareFile("left.hex"));
      await expect(page.locator("#fileHint")).toHaveText("韌體判定為 L 側");
      await expect(page.locator("#flashButton")).toBeEnabled();
      await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");
      await expect(station(page, "L")).toHaveAttribute("aria-pressed", "true");
      await expect(station(page, "L")).toBeEnabled();
      await expect(station(page, "R")).toBeDisabled();
    });
  }

  test("an aborted inspect request falls back to manual side selection", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    let requests = 0;
    await page.route(INSPECT_ROUTE, (route) => {
      requests += 1;
      return route.abort("failed");
    });

    await page.setInputFiles("#firmware", firmwareFile("any.hex"));
    await expect(page.locator("#fileHint")).toHaveText(/KB · 僅本次作業/);
    expect(requests).toBe(1);
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(page.locator("#flashButton")).toBeEnabled();
  });

  test("a disabled answer for a sideDetection project keeps manual selection", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    const bodies: (string | null)[] = [];
    await routeInspect(page, { "a.hex": { status: "disabled", side: "", message: "" } }, bodies);

    await page.setInputFiles("#firmware", firmwareFile("a.hex"));
    await expect(page.locator("#fileHint")).toHaveText(/KB · 僅本次作業/);
    expect(bodies).toHaveLength(1);
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(station(page, "L")).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#flashButton")).toBeEnabled();
    await expect(page.locator(".log-line", { hasText: "a.hex：" })).toHaveCount(0);
  });

  test("switching projects while inspecting ignores the old answer", async ({ page }) => {
    const projects = {
      projects: [detectProjectState("proj-a", "專案甲", true), detectProjectState("proj-b", "專案乙", true)],
    };
    await gotoApp(page, projects);
    const gate = makeGate();
    await routeInspect(page, { "right.hex": DETECTED_R }, [], () => gate.opened);

    await page.setInputFiles("#firmware", firmwareFile("right.hex"));
    await expect(page.locator("#fileHint")).toHaveText("判定側別中…");
    await tab(page, "proj-b").click();
    await expect(page.locator("#fileName")).toHaveText("選擇 .hex 韌體");

    const staleDone = inspectDone(page, "right.hex");
    gate.open();
    await staleDone;
    await settle(page, projects);

    await expect(page.locator(".log-line", { hasText: "right.hex：" })).toHaveCount(0);
    await expect(station(page, "L")).toHaveAttribute("aria-pressed", "true");
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(page.locator("#fileHint")).toHaveText("檔案不會嵌入程式");
    await expect(page.locator("#flashButton")).toBeDisabled();
  });

  test("an answer that arrives while busy still locks the side after busy ends", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    const inspectGate = makeGate();
    await routeInspect(page, { "right.hex": DETECTED_R }, [], () => inspectGate.opened);
    const detectGate = makeGate();
    await page.route(DETECT_ROUTE, async (route) => {
      await detectGate.opened;
      await route.fulfill({
        status: 200,
        contentType: "application/json; charset=utf-8",
        body: JSON.stringify({
          jlink: { found: true, message: "J-Link 已連接" },
          mcu: { found: true, message: "MCU 已連接" },
          serials: [],
        }),
      });
    });

    await page.setInputFiles("#firmware", firmwareFile("right.hex"));
    await expect(page.locator("#fileHint")).toHaveText("判定側別中…");
    await page.locator("#detectButton").click();
    await expect(page.locator("body")).toHaveClass(/busy/);

    inspectGate.open();
    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 R 側");
    await expect(station(page, "L")).toBeDisabled();
    await expect(station(page, "R")).toBeDisabled();

    detectGate.open();
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(station(page, "R")).toBeEnabled();
    await expect(station(page, "R")).toHaveAttribute("aria-pressed", "true");
    await expect(station(page, "L")).toBeDisabled();
    await expect(page.locator("#flashButton")).toBeEnabled();
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 R");
  });

  test("picking the same file name again inspects it again", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    const bodies: (string | null)[] = [];
    await routeInspect(page, { "same.hex": DETECTED_L }, bodies);
    const picker = page.locator('label.file-drop[for="firmware"]');

    let chooser = page.waitForEvent("filechooser");
    await picker.click();
    await (await chooser).setFiles(firmwareFile("same.hex"));
    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 L 側");
    await expect(station(page, "R")).toBeDisabled();

    chooser = page.waitForEvent("filechooser");
    await picker.click();
    const second = await chooser;
    // Until the dialog answers, the page shows no file, so a cancel leaves
    // nothing stale behind.
    expect(await page.locator("#firmware").evaluate((el: HTMLInputElement) => el.files!.length)).toBe(0);
    await expect(page.locator("#fileName")).toHaveText("選擇 .hex 韌體");
    await expect(page.locator("#fileHint")).toHaveText("檔案不會嵌入程式");
    await expect(station(page, "R")).toBeEnabled();
    await expect(page.locator("#flashButton")).toBeDisabled();

    await second.setFiles(firmwareFile("same.hex"));
    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 L 側");
    expect(bodies).toHaveLength(2);
  });

  test("a sideDetection change on the selected project drops the firmware", async ({ page }) => {
    const state = await gotoApp(page, ONE_DETECT_PROJECT());
    await routeInspect(page, { "right.hex": DETECTED_R });
    await page.setInputFiles("#firmware", firmwareFile("right.hex"));
    await expect(station(page, "L")).toBeDisabled();

    state.projects = [detectProjectState("proj-a", "專案甲", false)];
    await expect(page.locator(".log-line", { hasText: "專案清單已變更" })).toHaveCount(1, { timeout: 10_000 });
    await expect(page.locator("#fileName")).toHaveText("選擇 .hex 韌體");
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await expect(page.locator("#flashButton")).toBeDisabled();
  });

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

  for (const failure of ["network error", "HTTP 500"] as const) {
    test(`inspect ${failure} says the side is undetermined and keeps manual selection`, async ({ page }) => {
      await gotoApp(page, ONE_DETECT_PROJECT());
      await page.route(INSPECT_ROUTE, (route) =>
        failure === "network error"
          ? route.abort("failed")
          : route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "boom" }) }),
      );

      await page.setInputFiles("#firmware", firmwareFile("any.hex"));
      await expect(page.locator("#fileHint")).toHaveText(/^\d+ KB · 僅本次作業 · 無法判定側別，燒錄時仍會檢查$/);
      const line = page.locator(".log-line", { hasText: "無法判定側別，燒錄時仍會檢查" });
      await expect(line).toHaveCount(1);
      await expect(line).toHaveClass(/info/);
      await expect(line).not.toHaveClass(/error/);
      await expect(station(page, "L")).toBeEnabled();
      await expect(station(page, "R")).toBeEnabled();
      await expect(page.locator("#flashButton")).toBeEnabled();
    });
  }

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

    const staleDone = inspectDone(page, "old.hex");
    gate.open();
    await staleDone;
    await settle(page, ONE_DETECT_PROJECT());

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

  test("a non-.hex file is not inspected and releases the side lock", async ({ page }) => {
    await gotoApp(page, ONE_DETECT_PROJECT());
    const bodies: (string | null)[] = [];
    await routeInspect(page, { "right.hex": DETECTED_R, "left.hex": DETECTED_L }, bodies);

    await page.setInputFiles("#firmware", firmwareFile("firmware.bin"));
    await expect(page.locator("#fileHint")).toHaveText("只支援 .hex 韌體，請重新選擇");
    await expect(page.locator("#flashButton")).toBeDisabled();
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();

    await page.setInputFiles("#firmware", firmwareFile("right.hex"));
    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 R 側");
    await expect(station(page, "L")).toBeDisabled();

    await page.setInputFiles("#firmware", firmwareFile("right.bin"));
    await expect(page.locator("#fileHint")).toHaveText("只支援 .hex 韌體，請重新選擇");
    await expect(page.locator("#flashButton")).toBeDisabled();
    await expect(station(page, "L")).toBeEnabled();
    await expect(station(page, "R")).toBeEnabled();
    await settle(page, ONE_DETECT_PROJECT());
    expect(bodies.map(uploadedName)).toEqual(["right.hex"]);

    await page.setInputFiles("#firmware", firmwareFile("left.hex"));
    await expect(page.locator("#fileHint")).toHaveText("韌體判定為 L 側");
    await expect(page.locator("#flashButton")).toBeEnabled();
    await expect(page.locator("#flashButton")).toHaveText("開始燒錄 L");
    await expect(station(page, "R")).toBeDisabled();
  });
});
