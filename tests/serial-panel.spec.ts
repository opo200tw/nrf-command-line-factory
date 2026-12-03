import { test, expect, Page, Route } from "@playwright/test";
import fs from "node:fs";
import path from "node:path";
import {
  gotoApp,
  defaultState,
  firmwareFile,
  makeGate,
  projectState,
  AppState,
  ProjectState,
  INSPECT_ROUTE,
  STATE_ROUTE,
} from "./helpers";

// The serial panel: the optional `serials` field of a project in /api/state,
// the identityStatus of /api/inspect, and POST /api/serial-start. Mirrors
// renderSerials(), sendSerialStart() and the identity branch of inspectSide()
// in cmd/nrf-factory/web/index.html. Every serial and project here is made up.

const SERIAL_START_ROUTE = "**/api/serial-start";

type SerialPending = { side: "L" | "R"; serial: number; started: string; reason: string; flashed: boolean };
type Serials = {
  ready: boolean;
  start?: number;
  limit: number;
  nextL?: number;
  nextR?: number;
  pending?: SerialPending[];
  rework?: { old: number; new: number; doneL: boolean; doneR: boolean };
  problem?: string;
  fileWarning?: string;
};
type SerialConfirm = {
  start: number;
  pending?: { side: "L" | "R"; serial: number; flashed: boolean; mayReissue: boolean }[];
  skip?: { count: number; first: number; last: number };
  token: string;
};

const READY = (): Serials => ({ ready: true, start: 1000, limit: 99999, nextL: 1021, nextR: 1020 });

const PENDING_TWO: SerialPending[] = [
  { side: "L", serial: 1021, started: "2026-12-04T02:15:30Z", reason: "燒錄未完成：連不上 J-Link", flashed: true },
  { side: "R", serial: 1020, started: "2026-12-04T03:05:09Z", reason: "讀回未完成", flashed: false },
];

function serialProject(id: string, name: string, serials?: Serials): ProjectState {
  const project = projectState(id, name) as ProjectState & { serials?: Serials };
  if (serials) project.serials = serials;
  return project;
}

function oneProject(serials?: Serials): Partial<AppState> {
  return { projects: [serialProject("proj-a", "專案甲", serials)] };
}

function setSerials(state: AppState, id: string, serials: Serials) {
  const project = state.projects!.find((item) => item.id === id) as ProjectState & { serials?: Serials };
  project.serials = serials;
}

function formField(body: string | null, name: string): string | null {
  const match = new RegExp(`name="${name}"\\r\\n\\r\\n([^\\r]*)\\r\\n`).exec(body || "");
  return match ? match[1] : null;
}

const panel = (page: Page) => page.locator("#serialPanel");
const flashButton = (page: Page) => page.locator("#flashButton");
const station = (page: Page, side: "L" | "R") => page.locator(`.station[data-side="${side}"]`);
const tab = (page: Page, id: string) => page.locator(`#projectTabs .project-tab[data-project="${id}"]`);
const confirmBox = (page: Page) => page.locator("#serialConfirm");

async function routeInspect(page: Page, identityStatus?: "shared" | "hasRecord", identityMessage?: string) {
  await page.route(INSPECT_ROUTE, (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ status: "disabled", side: "", message: "", identityStatus, identityMessage }),
    }),
  );
}

async function pickFirmware(page: Page, name = "shared.hex") {
  const inspected = page.waitForResponse((response) => response.url().endsWith("/api/inspect"));
  await page.setInputFiles("#firmware", firmwareFile(name));
  await inspected;
}

type SerialRequest = { body: string | null; token: string | undefined };

async function routeSerialStart(
  page: Page,
  answers: ({ status: number; error: string } | { body: object })[],
  requests: SerialRequest[],
  gate?: Promise<void>,
  onAnswer?: (index: number) => void,
) {
  await page.route(SERIAL_START_ROUTE, async (route: Route) => {
    requests.push({ body: route.request().postData(), token: route.request().headers()["x-nrf-factory-token"] });
    if (gate) await gate;
    const answer = answers[requests.length - 1];
    onAnswer?.(requests.length - 1);
    if (!answer) {
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "unexpected" }) });
    } else if ("body" in answer) {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(answer.body) });
    } else {
      await route.fulfill({ status: answer.status, contentType: "application/json", body: JSON.stringify({ error: answer.error }) });
    }
  });
}

function doneBody(serials: Serials) {
  return { status: "done", state: defaultState(oneProject(serials)) };
}

function confirmBody(confirm: SerialConfirm) {
  return { status: "confirm", confirm };
}

async function submitStart(page: Page, value: string) {
  await page.locator("#serialStartInput").fill(value);
  await page.locator("#serialStartButton").click();
}

function nextStatePoll(page: Page) {
  return page.waitForResponse((response) => response.url().endsWith("/api/state"), { timeout: 8000 });
}

// Screenshots for the pull request are taken only when SERIAL_PANEL_SHOTS
// names a directory outside the repository.
async function shot(page: Page, name: string) {
  const dir = process.env.SERIAL_PANEL_SHOTS;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  await page.locator(".control-panel").screenshot({ path: path.join(dir, name) });
}

test.describe("serial panel", () => {
  test.use({ timezoneId: "Asia/Taipei" });

  test("no serials: panel absent and the flash button text unchanged", async ({ page }) => {
    await gotoApp(page, oneProject());
    await page.setInputFiles("#firmware", firmwareFile());

    await expect(flashButton(page)).toBeEnabled();
    await expect(panel(page)).toBeHidden();
    await expect(flashButton(page)).toHaveText("開始燒錄 L");
    await station(page, "R").click();
    await expect(flashButton(page)).toHaveText("開始燒錄 R");
  });

  test("ready: start, limit and the next serial of each side; the flash button shows the planned serial", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    await routeInspect(page, "shared");
    await pickFirmware(page);

    await expect(panel(page)).toBeVisible();
    await expect(page.locator("#serialStart")).toHaveText("1000");
    await expect(page.locator("#serialLimit")).toHaveText("99999");
    await expect(page.locator("#serialNextL")).toHaveText("1021");
    await expect(page.locator("#serialNextR")).toHaveText("1020");
    await expect(page.locator("#serialBlocked")).toBeHidden();
    await expect(page.locator("#serialFileWarning")).toBeHidden();
    await expect(page.locator("#serialPendingBlock")).toBeHidden();
    await expect(page.locator("#serialRework")).toBeHidden();
    await expect(flashButton(page)).toHaveText("開始燒錄 L · 預定流水號 1021");
    await expect(flashButton(page)).toBeEnabled();
    await station(page, "R").click();
    await expect(flashButton(page)).toHaveText("開始燒錄 R · 預定流水號 1020");
    await shot(page, "1-ready.png");
  });

  test("serial 0 is shown as a serial, not as missing", async ({ page }) => {
    await gotoApp(page, oneProject({ ready: true, start: 0, limit: 10, nextL: 0, nextR: 0 }));

    await expect(page.locator("#serialStart")).toHaveText("0");
    await expect(page.locator("#serialNextL")).toHaveText("0");
    await expect(flashButton(page)).toHaveText("開始燒錄 L · 預定流水號 0");
  });

  test("start unset: shown as unset, no next serial, flash disabled with guidance", async ({ page }) => {
    await gotoApp(page, oneProject({ ready: false, limit: 500 }));
    await routeInspect(page, "shared");
    await pickFirmware(page);

    await expect(page.locator("#serialStart")).toHaveText("尚未設定");
    await expect(page.locator("#serialLimit")).toHaveText("500");
    await expect(page.locator("#serialNextL")).toHaveText("沒有可配的號");
    await expect(page.locator("#serialNextR")).toHaveText("沒有可配的號");
    await expect(page.locator("#serialBlocked")).toBeVisible();
    await expect(page.locator("#serialBlocked")).toContainText("尚未設定起始流水號");
    await expect(page.locator("#serialStartForm")).toBeVisible();
    await expect(flashButton(page)).toHaveText("開始燒錄 L");
    await expect(flashButton(page)).toBeDisabled();
  });

  test("ready but one side has no serial left: that side shows none and the button has no planned serial", async ({ page }) => {
    await gotoApp(page, oneProject({ ready: true, start: 1, limit: 9, nextR: 9 }));
    await routeInspect(page, "shared");
    await pickFirmware(page);

    await expect(page.locator("#serialNextL")).toHaveText("沒有可配的號");
    await expect(page.locator("#serialNextR")).toHaveText("9");
    await expect(flashButton(page)).toHaveText("開始燒錄 L");
    await expect(flashButton(page)).toBeEnabled();
  });

  test("pending entries, rework and the file warning are shown; the warning does not disable flash", async ({ page }) => {
    await gotoApp(
      page,
      oneProject({
        ...READY(),
        pending: PENDING_TWO,
        rework: { old: 50, new: 121, doneL: true, doneR: false },
        fileWarning: "配號紀錄檔接近大小上限（15.2 MiB，上限 16 MiB）",
      }),
    );
    await routeInspect(page, "shared");
    await pickFirmware(page);

    const items = page.locator("#serialPending li");
    await expect(items).toHaveCount(2);
    await expect(items.nth(0)).toHaveText(
      "L 側 · 流水號 1021 · 開始於 2026-12-04 10:15:30 · 已執行過燒錄指令 · 原因：燒錄未完成：連不上 J-Link",
    );
    await expect(items.nth(1)).toHaveText("R 側 · 流水號 1020 · 開始於 2026-12-04 11:05:09 · 沒有執行過燒錄指令 · 原因：讀回未完成");
    await expect(page.locator("#serialRework")).toHaveText("重工進行中：舊號 50，新號 121；新號 L 已完成、R 尚未完成");
    await expect(page.locator("#serialRework").locator("button")).toHaveCount(0);
    await expect(page.locator("#serialPendingBlock button")).toHaveCount(0);
    const warning = page.locator("#serialFileWarning");
    await expect(warning).toHaveText("配號紀錄檔接近大小上限（15.2 MiB，上限 16 MiB）");
    await expect(warning).toHaveClass("serial-notice");
    await expect(page.locator("#serialBlocked")).toBeHidden();
    await expect(flashButton(page)).toBeEnabled();
    await shot(page, "2-pending-rework-warning.png");
  });

  test("problem: shown in the error style and flash disabled", async ({ page }) => {
    await gotoApp(page, oneProject({ ready: false, limit: 99999, problem: "配號紀錄檔內容無效，請聯絡工程人員" }));
    await routeInspect(page, "shared");
    await pickFirmware(page);

    const blocked = page.locator("#serialBlocked");
    await expect(blocked).toHaveText("配號紀錄檔內容無效，請聯絡工程人員");
    await expect(blocked).toHaveClass("serial-error");
    await expect(page.locator("#serialBody")).toBeHidden();
    await expect(flashButton(page)).toBeDisabled();
  });

  test("switching between a project with serials and one without shows and hides the whole panel", async ({ page }) => {
    await gotoApp(page, {
      projects: [serialProject("proj-a", "專案甲", { ...READY(), pending: PENDING_TWO }), serialProject("proj-b", "專案乙")],
    });

    await tab(page, "proj-a").click();
    await expect(panel(page)).toBeVisible();
    await expect(flashButton(page)).toHaveText("開始燒錄 L · 預定流水號 1021");

    await tab(page, "proj-b").click();
    await expect(panel(page)).toBeHidden();
    await expect(page.locator("#serialPending li:visible")).toHaveCount(0);
    await expect(flashButton(page)).toHaveText("開始燒錄 L");
    await page.setInputFiles("#firmware", firmwareFile());
    await expect(flashButton(page)).toBeEnabled();

    await tab(page, "proj-a").click();
    await expect(panel(page)).toBeVisible();
    await expect(flashButton(page)).toHaveText("開始燒錄 L · 預定流水號 1021");
  });

  test("project not ready only blocks itself: switching to a project without serials enables flash", async ({ page }) => {
    await gotoApp(page, {
      projects: [serialProject("proj-a", "專案甲", { ready: false, limit: 500 }), serialProject("proj-b", "專案乙")],
    });
    await tab(page, "proj-a").click();
    await routeInspect(page, "shared");
    await pickFirmware(page);
    await expect(flashButton(page)).toBeDisabled();

    await tab(page, "proj-b").click();
    await page.setInputFiles("#firmware", firmwareFile());
    await expect(flashButton(page)).toBeEnabled();
  });

  test("inspect hasRecord disables flash and shows the identity message", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    await routeInspect(page, "hasRecord", "此專案只接受共用檔：這個韌體檔已帶裝置識別紀錄");
    await pickFirmware(page, "with-record.hex");

    await expect(page.locator("#fileHint")).toHaveText("此專案只接受共用檔：這個韌體檔已帶裝置識別紀錄");
    const line = page.locator(".log-line", { hasText: "with-record.hex：此專案只接受共用檔：這個韌體檔已帶裝置識別紀錄" });
    await expect(line).toHaveCount(1);
    await expect(line).toHaveClass(/error/);
    await expect(flashButton(page)).toBeDisabled();
    await expect(station(page, "L")).toBeDisabled();
    await expect(station(page, "R")).toBeDisabled();
  });

  test("inspect shared or without identityStatus keeps flash enabled", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    await routeInspect(page, "shared");
    await pickFirmware(page, "a.hex");
    await expect(flashButton(page)).toBeEnabled();
    await expect(page.locator("#fileHint")).toHaveText(/KB · 僅本次作業/);

    await page.unroute(INSPECT_ROUTE);
    await routeInspect(page);
    await pickFirmware(page, "b.hex");
    await expect(flashButton(page)).toBeEnabled();
  });

  test("set start: done updates the panel from the returned state", async ({ page }) => {
    const state = await gotoApp(page, oneProject({ ready: false, limit: 99999 }));
    const updated: Serials = { ready: true, start: 2000, limit: 99999, nextL: 2000, nextR: 2000 };
    const requests: SerialRequest[] = [];
    await routeSerialStart(page, [{ body: doneBody(updated) }], requests, undefined, () => setSerials(state, "proj-a", updated));

    await submitStart(page, "2000");
    await expect(page.locator("#serialStart")).toHaveText("2000", { timeout: 1500 });
    await expect(page.locator("#serialNextL")).toHaveText("2000");
    await expect(page.locator("#serialBlocked")).toBeHidden();
    await expect(page.locator("#serialStartMessage")).toHaveText("起始流水號已設定為 2000");
    await expect(flashButton(page)).toHaveText("開始燒錄 L · 預定流水號 2000");
    expect(requests).toHaveLength(1);
    expect(formField(requests[0].body, "project")).toBe("proj-a");
    expect(formField(requests[0].body, "start")).toBe("2000");
    expect(formField(requests[0].body, "confirm")).toBe("");
    expect(requests[0].token).toBe("playwright");
  });

  test("set start: start 0 is sent as typed", async ({ page }) => {
    await gotoApp(page, oneProject({ ready: false, limit: 99999 }));
    const requests: SerialRequest[] = [];
    await routeSerialStart(page, [{ body: doneBody({ ready: true, start: 0, limit: 99999, nextL: 0, nextR: 0 }) }], requests);

    await submitStart(page, "0");
    await expect(page.locator("#serialStartMessage")).toHaveText("起始流水號已設定為 0");
    expect(formField(requests[0].body, "start")).toBe("0");
  });

  test("set start: confirm lists the facts, and confirming resends the same start with the token", async ({ page }) => {
    const state = await gotoApp(page, oneProject({ ...READY(), pending: PENDING_TWO }));
    const updated: Serials = { ready: true, start: 1003, limit: 99999, nextL: 1004, nextR: 1004 };
    const requests: SerialRequest[] = [];
    await routeSerialStart(
      page,
      [
        {
          body: confirmBody({
            start: 1003,
            pending: [
              { side: "L", serial: 1021, flashed: true, mayReissue: true },
              { side: "R", serial: 1020, flashed: false, mayReissue: true },
            ],
            skip: { count: 3, first: 1003, last: 1010 },
            token: "tok-first",
          }),
        },
        { body: doneBody(updated) },
      ],
      requests,
      undefined,
      (index) => {
        if (index === 1) setSerials(state, "proj-a", updated);
      },
    );

    await submitStart(page, "1003");
    const facts = page.locator("#serialConfirmFacts li");
    await expect(confirmBox(page)).toBeVisible();
    await expect(facts).toHaveText([
      "新的起始流水號：1003",
      "會清掉 L 側尚未確認的那一筆：流水號 1021（已執行過燒錄指令）；這一號清掉後沒有作廢，之後可能再配給另一片板子",
      "會清掉 R 側尚未確認的那一筆：流水號 1020（沒有執行過燒錄指令）；這一號清掉後沒有作廢，之後可能再配給另一片板子",
      "會跳過 3 個號，最小 1003、最大 1010",
    ]);
    await expect(confirmBox(page)).not.toContainText("已用過");
    await expect(page.locator("#serialConfirmChanged")).toBeHidden();
    await expect(page.locator("#serialStart")).toHaveText("1000");
    await shot(page, "3-confirm.png");

    await nextStatePoll(page);
    await expect(confirmBox(page)).toBeVisible();
    await page.locator("#serialConfirmButton").click();

    await expect(confirmBox(page)).toBeHidden();
    await expect(page.locator("#serialStart")).toHaveText("1003", { timeout: 1500 });
    expect(requests).toHaveLength(2);
    expect(formField(requests[1].body, "project")).toBe("proj-a");
    expect(formField(requests[1].body, "start")).toBe("1003");
    expect(formField(requests[1].body, "confirm")).toBe("tok-first");
    expect(requests[1].token).toBe("playwright");
  });

  test("set start: a pending without mayReissue and a single skipped serial", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const requests: SerialRequest[] = [];
    await routeSerialStart(
      page,
      [
        {
          body: confirmBody({
            start: 1030,
            pending: [{ side: "L", serial: 1021, flashed: false, mayReissue: false }],
            skip: { count: 1, first: 1031, last: 1031 },
            token: "tok",
          }),
        },
      ],
      requests,
    );

    await submitStart(page, "1030");
    await expect(page.locator("#serialConfirmFacts li")).toHaveText([
      "新的起始流水號：1030",
      "會清掉 L 側尚未確認的那一筆：流水號 1021（沒有執行過燒錄指令）",
      "會跳過的號：1031（共 1 個）",
    ]);
  });

  test("set start: facts changed during confirm ask again with the new facts", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const requests: SerialRequest[] = [];
    await routeSerialStart(
      page,
      [
        { body: confirmBody({ start: 900, skip: { count: 2, first: 1000, last: 1001 }, token: "tok-a" }) },
        {
          body: confirmBody({
            start: 900,
            pending: [{ side: "R", serial: 1020, flashed: true, mayReissue: true }],
            skip: { count: 3, first: 1000, last: 1020 },
            token: "tok-b",
          }),
        },
        { body: doneBody({ ready: true, start: 900, limit: 99999, nextL: 900, nextR: 900 }) },
      ],
      requests,
    );

    await submitStart(page, "900");
    await expect(page.locator("#serialConfirmFacts li")).toHaveCount(2);
    await page.locator("#serialConfirmButton").click();

    await expect(page.locator("#serialConfirmChanged")).toBeVisible();
    await expect(page.locator("#serialConfirmFacts li")).toHaveText([
      "新的起始流水號：900",
      "會清掉 R 側尚未確認的那一筆：流水號 1020（已執行過燒錄指令）；這一號清掉後沒有作廢，之後可能再配給另一片板子",
      "會跳過 3 個號，最小 1000、最大 1020",
    ]);
    await expect(page.locator("#serialStart")).toHaveText("1000");
    await expect(page.locator("#serialStartMessage")).toBeHidden();
    expect(formField(requests[1].body, "confirm")).toBe("tok-a");

    await page.locator("#serialConfirmButton").click();
    await expect(confirmBox(page)).toBeHidden();
    await expect(page.locator("#serialStartMessage")).toHaveText("起始流水號已設定為 900");
    expect(requests).toHaveLength(3);
    expect(formField(requests[2].body, "start")).toBe("900");
    expect(formField(requests[2].body, "confirm")).toBe("tok-b");
  });

  test("set start: cancelling the confirm sends no second request", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const requests: SerialRequest[] = [];
    await routeSerialStart(page, [{ body: confirmBody({ start: 5, skip: { count: 1, first: 1000, last: 1000 }, token: "t" }) }], requests);

    await submitStart(page, "5");
    await expect(confirmBox(page)).toBeVisible();
    await page.locator("#serialCancelButton").click();
    await expect(confirmBox(page)).toBeHidden();
    await nextStatePoll(page);
    expect(requests).toHaveLength(1);
    await expect(page.locator("#serialStart")).toHaveText("1000");
  });

  test("set start: a pending confirm is dropped when switching project", async ({ page }) => {
    await gotoApp(page, {
      projects: [serialProject("proj-a", "專案甲", READY()), serialProject("proj-b", "專案乙", READY())],
    });
    await tab(page, "proj-a").click();
    const requests: SerialRequest[] = [];
    await routeSerialStart(page, [{ body: confirmBody({ start: 5, skip: { count: 1, first: 1000, last: 1000 }, token: "t" }) }], requests);

    await submitStart(page, "5");
    await expect(confirmBox(page)).toBeVisible();
    await tab(page, "proj-b").click();
    await expect(confirmBox(page)).toBeHidden();
    await tab(page, "proj-a").click();
    await expect(confirmBox(page)).toBeHidden();
    expect(requests).toHaveLength(1);
  });

  for (const [status, error] of [
    [400, "起始流水號超出上限 99999"],
    [409, "重工進行中，不能變更起始流水號"],
  ] as const) {
    test(`set start: ${status} shows the server message and keeps the panel`, async ({ page }) => {
      await gotoApp(page, oneProject(READY()));
      const requests: SerialRequest[] = [];
      await routeSerialStart(page, [{ status, error }], requests);

      await submitStart(page, "123");
      const message = page.locator("#serialStartMessage");
      await expect(message).toHaveText(error);
      await expect(message).toHaveClass("serial-error");
      await expect(page.locator(".log-line.error", { hasText: error })).toHaveCount(1);
      await expect(page.locator("#serialStart")).toHaveText("1000");
      await expect(page.locator("#serialNextL")).toHaveText("1021");
    });
  }

  test("set start: a 409 on the confirming request shows the message and closes the confirm", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const requests: SerialRequest[] = [];
    await routeSerialStart(
      page,
      [
        { body: confirmBody({ start: 5, skip: { count: 1, first: 1000, last: 1000 }, token: "t" }) },
        { status: 409, error: "燒錄進行中，無法設定起始流水號" },
      ],
      requests,
    );

    await submitStart(page, "5");
    await page.locator("#serialConfirmButton").click();
    await expect(page.locator("#serialStartMessage")).toHaveText("燒錄進行中，無法設定起始流水號");
    await expect(confirmBox(page)).toBeHidden();
    await expect(page.locator("#serialStart")).toHaveText("1000");
  });

  for (const value of ["", "  ", "12a", "-1", "1.5", "0x10", "１２"]) {
    test(`set start: input ${JSON.stringify(value)} is not sent`, async ({ page }) => {
      await gotoApp(page, oneProject(READY()));
      const requests: SerialRequest[] = [];
      await routeSerialStart(page, [], requests);

      await submitStart(page, value);
      await expect(page.locator("#serialStartMessage")).toHaveText("起始流水號必須是十進位的 0 以上整數，請重新輸入");
      await nextStatePoll(page);
      expect(requests).toHaveLength(0);
    });
  }

  test("set start: disabled while the backend is busy and while the request is in flight", async ({ page }) => {
    const state = await gotoApp(page, { ...oneProject(READY()), busy: true });
    await expect(page.locator("#serialStartButton")).toBeDisabled();

    state.busy = false;
    await expect(page.locator("#serialStartButton")).toBeEnabled({ timeout: 8000 });
    await routeInspect(page, "shared");
    await pickFirmware(page);
    await expect(flashButton(page)).toBeEnabled();

    const gate = makeGate();
    const requests: SerialRequest[] = [];
    await routeSerialStart(page, [{ body: confirmBody({ start: 5, skip: { count: 1, first: 1000, last: 1000 }, token: "t" }) }], requests, gate.opened);
    await submitStart(page, "5");
    await expect(page.locator("#serialStartButton")).toBeDisabled();
    await expect(flashButton(page)).toBeDisabled();
    gate.open();
    await expect(confirmBox(page)).toBeVisible();
    await expect(page.locator("#serialStartButton")).toBeEnabled();
    await expect(page.locator("#serialConfirmButton")).toBeEnabled();

    state.busy = true;
    await expect(page.locator("#serialConfirmButton")).toBeDisabled({ timeout: 8000 });
    await expect(page.locator("#serialStartButton")).toBeDisabled();
  });

  test("a long problem without spaces does not make the page scroll sideways", async ({ page }) => {
    const longPath = "C:\\Users\\operator\\AppData\\Local\\nrf-factory\\" + "serials_example_project_".repeat(20) + "ledger.json";
    await gotoApp(page, oneProject({ ready: false, limit: 9007199254740991, problem: `配號紀錄檔的路徑過長：${longPath}` }));

    await expect(page.locator("#serialBlocked")).toContainText("路徑過長");
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow).toBeLessThanOrEqual(0);
  });

  test("sixteen-digit values keep the facts in two even columns", async ({ page }) => {
    await gotoApp(page, oneProject({ ready: true, start: 1000000000000000, limit: 9007199254740991, nextL: 1000000000000001, nextR: 1000000000000002 }));

    const boxes = await page.locator(".serial-facts > div").evaluateAll((cells) =>
      cells.map((cell) => {
        const value = cell.querySelector("dd")!;
        const box = cell.getBoundingClientRect();
        return { left: box.left, top: box.top, right: box.right, valueRight: value.getBoundingClientRect().right };
      }),
    );
    expect(boxes).toHaveLength(4);
    expect(boxes[0].top).toBe(boxes[1].top);
    expect(boxes[2].top).toBe(boxes[3].top);
    expect(boxes[2].top).toBeGreaterThan(boxes[0].top);
    expect(boxes[0].left).toBe(boxes[2].left);
    for (const box of boxes) expect(box.valueRight).toBeLessThanOrEqual(box.right + 0.5);
    expect(boxes[0].right).toBeLessThan(boxes[1].left);
  });

  test("set start: cancel is disabled while the confirming request is in flight", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const gate = makeGate();
    const requests: SerialRequest[] = [];
    await page.route(SERIAL_START_ROUTE, async (route) => {
      requests.push({ body: route.request().postData(), token: undefined });
      if (requests.length === 2) await gate.opened;
      const body =
        requests.length === 1
          ? confirmBody({ start: 5, skip: { count: 1, first: 1000, last: 1000 }, token: "t" })
          : doneBody({ ready: true, start: 5, limit: 99999, nextL: 5, nextR: 5 });
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(body) });
    });

    await submitStart(page, "5");
    await expect(page.locator("#serialCancelButton")).toBeEnabled();
    await page.locator("#serialConfirmButton").click();
    await expect.poll(() => requests.length).toBe(2);
    await expect(page.locator("#serialCancelButton")).toBeDisabled();
    gate.open();
    await expect(page.locator("#serialStartMessage")).toHaveText("起始流水號已設定為 5");
  });

  // A state poll already in flight when the request starts clears busy early,
  // which is the only way the tabs can be clicked while the request is open.
  async function answerAfterSwitchingProject(page: Page, answer: { status: number; error: string } | { body: object }) {
    await gotoApp(page, {
      projects: [serialProject("proj-a", "專案甲", READY()), serialProject("proj-b", "專案乙", READY())],
    });
    await tab(page, "proj-a").click();
    const pollGate = makeGate();
    let holdPoll = true;
    await page.route(STATE_ROUTE, async (route) => {
      if (holdPoll) {
        holdPoll = false;
        await pollGate.opened;
      }
      await route.fallback();
    });
    const serialGate = makeGate();
    const requests: SerialRequest[] = [];
    await routeSerialStart(page, [answer], requests, serialGate.opened);

    await page.waitForRequest((request) => request.url().endsWith("/api/state"), { timeout: 8000 });
    await submitStart(page, "5");
    await expect.poll(() => requests.length).toBe(1);
    await expect(tab(page, "proj-b")).toBeDisabled();
    pollGate.open();
    await expect(tab(page, "proj-b")).toBeEnabled();
    await tab(page, "proj-b").click();
    serialGate.open();
    await expect(page.locator("#serialStartButton")).toBeEnabled();
  }

  test("set start: a confirm that comes back after switching project is not shown", async ({ page }) => {
    await answerAfterSwitchingProject(page, {
      body: confirmBody({ start: 5, skip: { count: 1, first: 1000, last: 1000 }, token: "t" }),
    });
    expect(await confirmBox(page).isHidden()).toBe(true);
    await tab(page, "proj-a").click();
    expect(await confirmBox(page).isHidden()).toBe(true);
  });

  test("set start: a done message that comes back after switching project is not shown there", async ({ page }) => {
    await answerAfterSwitchingProject(page, {
      body: {
        status: "done",
        state: defaultState({
          projects: [
            serialProject("proj-a", "專案甲", { ready: true, start: 5, limit: 99999, nextL: 5, nextR: 5 }),
            serialProject("proj-b", "專案乙", READY()),
          ],
        }),
      },
    });
    await expect(page.locator(".log-line.success", { hasText: "起始流水號已設定為 5" })).toHaveCount(1);
    expect(await page.locator("#serialStartMessage").isHidden()).toBe(true);
  });

  test("set start: an error that comes back after switching project is not shown there", async ({ page }) => {
    await answerAfterSwitchingProject(page, { status: 409, error: "重工進行中，不能變更起始流水號" });
    await expect(page.locator(".log-line.error", { hasText: "重工進行中，不能變更起始流水號" })).toHaveCount(1);
    expect(await page.locator("#serialStartMessage").isHidden()).toBe(true);
  });

  test("set start: leading zeros are dropped from the value sent and the message", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const requests: SerialRequest[] = [];
    await routeSerialStart(
      page,
      [
        { body: doneBody({ ready: true, start: 7, limit: 99999, nextL: 7, nextR: 7 }) },
        { body: doneBody({ ready: true, start: 0, limit: 99999, nextL: 0, nextR: 0 }) },
      ],
      requests,
    );

    await submitStart(page, "007");
    await expect(page.locator("#serialStartMessage")).toHaveText("起始流水號已設定為 7");
    expect(formField(requests[0].body, "start")).toBe("7");
    await submitStart(page, "000");
    await expect(page.locator("#serialStartMessage")).toHaveText("起始流水號已設定為 0");
    expect(formField(requests[1].body, "start")).toBe("0");
  });

  test("set start: editing the input closes an open confirm", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const requests: SerialRequest[] = [];
    await routeSerialStart(page, [{ body: confirmBody({ start: 5, skip: { count: 1, first: 1000, last: 1000 }, token: "t" }) }], requests);

    await submitStart(page, "5");
    await expect(confirmBox(page)).toBeVisible();
    await page.locator("#serialStartInput").fill("6");
    await expect(confirmBox(page)).toBeHidden();
    expect(requests).toHaveLength(1);
  });

  test("set start: a confirm closes when the project loses serials", async ({ page }) => {
    const state = await gotoApp(page, oneProject(READY()));
    const requests: SerialRequest[] = [];
    await routeSerialStart(page, [{ body: confirmBody({ start: 5, skip: { count: 1, first: 1000, last: 1000 }, token: "t" }) }], requests);

    await submitStart(page, "5");
    await expect(confirmBox(page)).toBeVisible();
    const project = state.projects![0] as ProjectState & { serials?: Serials };
    delete project.serials;
    await expect(panel(page)).toBeHidden({ timeout: 8000 });
    project.serials = READY();
    await expect(panel(page)).toBeVisible({ timeout: 8000 });
    await expect(confirmBox(page)).toBeHidden();
  });

  test("serials-only project: flash stays disabled until inspect answers, with its own waiting text", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const gate = makeGate();
    await page.route(INSPECT_ROUTE, async (route) => {
      await gate.opened;
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "boom" }) });
    });

    await page.setInputFiles("#firmware", firmwareFile("shared.hex"));
    await expect(page.locator("#fileName")).toHaveText("shared.hex");
    await expect(flashButton(page)).toBeDisabled();
    await expect(page.locator("#fileHint")).toHaveText("檢查韌體檔中…");
    gate.open();
    await expect(page.locator("#fileHint")).toHaveText(/^\d+ KB · 僅本次作業$/);
    await expect(flashButton(page)).toBeEnabled();
  });

  test("serials with side detection keeps the side-detection waiting text", async ({ page }) => {
    const project = serialProject("proj-a", "專案甲", READY());
    project.sideDetection = true;
    await gotoApp(page, { projects: [project] });
    const gate = makeGate();
    await page.route(INSPECT_ROUTE, async (route) => {
      await gate.opened;
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "boom" }) });
    });

    await page.setInputFiles("#firmware", firmwareFile("shared.hex"));
    await expect(page.locator("#fileHint")).toHaveText("判定側別中…");
    gate.open();
    await expect(page.locator("#fileHint")).toHaveText(/KB · 僅本次作業 · 無法判定側別，燒錄時仍會檢查$/);
  });
});
