import { test, expect, Page, Route } from "@playwright/test";
import fs from "node:fs";
import path from "node:path";
import {
  gotoApp,
  defaultState,
  firmwareFile,
  makeGate,
  ndjson,
  projectState,
  AppState,
  ProjectState,
  FLASH_ROUTE,
  INSPECT_ROUTE,
  STATE_ROUTE,
} from "./helpers";

// Every serial and project here is made up.

type Side = "L" | "R";
type SerialPending = { side: Side; serial: number; started: string; reason: string; flashed: boolean };
type Rework = { old: number; new: number; doneL: boolean; doneR: boolean };
type Serials = {
  ready: boolean;
  start?: number;
  limit: number;
  nextL?: number;
  nextR?: number;
  pending?: SerialPending[];
  rework?: Rework;
  problem?: string;
};

const READY = (): Serials => ({ ready: true, start: 1000, limit: 99999, nextL: 1021, nextR: 1020 });
const REWORK: Rework = { old: 50, new: 121, doneL: true, doneR: false };
const pendingOf = (side: Side, serial: number, flashed = true): SerialPending => ({
  side,
  serial,
  started: "2026-12-04T02:15:30Z",
  reason: flashed ? "燒錄未完成：連不上 J-Link" : "",
  flashed,
});

function serialProject(id: string, name: string, serials?: Serials): ProjectState {
  const project = projectState(id, name) as ProjectState & { serials?: Serials };
  if (serials) project.serials = serials;
  return project;
}

function oneProject(serials?: Serials): Partial<AppState> {
  return { projects: [serialProject("proj-a", "專案甲", serials)] };
}

function twoProjects(serials: Serials): Partial<AppState> {
  return { projects: [serialProject("proj-a", "專案甲", serials), serialProject("proj-b", "專案乙", READY())] };
}

function setSerials(state: AppState, id: string, serials: Serials) {
  const project = state.projects!.find((item) => item.id === id) as ProjectState & { serials?: Serials };
  project.serials = serials;
}

function formField(body: string | null, name: string): string | null {
  const match = new RegExp(`name="${name}"\\r\\n\\r\\n([^\\r]*)\\r\\n`).exec(body || "");
  return match ? match[1] : null;
}

function formFieldNames(body: string | null): string[] {
  return [...(body || "").matchAll(/name="([^"]+)"/g)].map((match) => match[1]);
}

const panel = (page: Page) => page.locator("#serialPanel");
const confirmBox = (page: Page) => page.locator("#serialConfirm");
const facts = (page: Page) => page.locator("#serialConfirmFacts li");
const message = (page: Page) => page.locator("#serialStartMessage");
const tab = (page: Page, id: string) => page.locator(`#projectTabs .project-tab[data-project="${id}"]`);

type Answer = { status: number; error: string } | { body: object };
type ActionRequest = { body: string | null; token: string | undefined };

async function routeAction(
  page: Page,
  route: string,
  answers: Answer[],
  requests: ActionRequest[],
  gate?: Promise<void>,
  onAnswer?: (index: number) => void,
) {
  await page.route(route, async (r: Route) => {
    requests.push({ body: r.request().postData(), token: r.request().headers()["x-nrf-factory-token"] });
    if (gate) await gate;
    const answer = answers[requests.length - 1];
    onAnswer?.(requests.length - 1);
    if (!answer) {
      await r.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "unexpected" }) });
    } else if ("body" in answer) {
      await r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(answer.body) });
    } else {
      await r.fulfill({ status: answer.status, contentType: "application/json", body: JSON.stringify({ error: answer.error }) });
    }
  });
}

function confirmBody(confirm: object) {
  return { status: "confirm", confirm };
}

function doneBody(serials: Serials, projects?: Partial<AppState>) {
  return { status: "done", state: defaultState(projects ?? oneProject(serials)) };
}

function nextStatePoll(page: Page) {
  return page.waitForResponse((response) => response.url().endsWith("/api/state"), { timeout: 8000 });
}

// Screenshots for the pull request are taken only when SERIAL_REWORK_SHOTS
// names a directory outside the repository.
async function shot(page: Page, name: string) {
  const dir = process.env.SERIAL_REWORK_SHOTS;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  await page.locator(".control-panel").screenshot({ path: path.join(dir, name) });
}

type ActionCase = {
  name: string;
  route: string;
  base: () => Serials;
  entry: string;
  trigger: (page: Page) => Promise<void>;
  params: Record<string, string>;
  first: object;
  changed: object;
  changedFacts: string[];
  afterDone: () => Serials;
  doneMessage: string;
  refusal: { status: number; error: string };
};

async function startRework(page: Page, value: string) {
  await page.locator("#reworkOldInput").fill(value);
  await page.locator("#reworkStartButton").click();
}

const START_FIRST = { old: 50, new: 121, oldDoneL: true, oldDoneR: true, oldVoid: false, oldHeld: false, oldUnrecorded: false, token: "tok-start-1" };
const CANCEL_FIRST = { old: 50, new: 121, doneL: true, doneR: false, voidsNew: true, oldVoid: true, token: "tok-cancel-1" };
const ABANDON_FIRST = { side: "L", serial: 1021, flashed: true, cancelsRework: false, otherPending: false, otherFlashed: false, otherDone: false, token: "tok-abandon-1" };

const ACTIONS: ActionCase[] = [
  {
    name: "rework start",
    route: "**/api/rework-start",
    base: READY,
    entry: "#reworkStartButton",
    trigger: (page) => startRework(page, "50"),
    params: { old: "50" },
    first: START_FIRST,
    changed: { ...START_FIRST, new: 122, oldDoneR: false, token: "tok-start-2" },
    changedFacts: [
      "舊號：50",
      "會配到的新號：122",
      "舊號 50 目前：L 已完成、R 沒有完成紀錄；沒有作廢",
      "開始重工後，這一副的 L、R 兩片都要重燒成新號 122；任一側用新號燒錄成功時，舊號 50 就作廢；在那之前取消重工，舊號不會作廢。重工進行中只能燒這一副的板子，也不能設定起始流水號",
    ],
    afterDone: () => ({ ...READY(), rework: { old: 50, new: 122, doneL: false, doneR: false } }),
    doneMessage: "已開始重工：舊號 50，新號 122",
    refusal: { status: 409, error: "L 側流水號 1021 上一筆沒有完成，不能開始重工；請先完成那一片或放棄那一筆" },
  },
  {
    name: "rework cancel",
    route: "**/api/rework-cancel",
    base: () => ({ ...READY(), rework: REWORK }),
    entry: "#reworkCancelButton",
    trigger: (page) => page.locator("#reworkCancelButton").click(),
    params: {},
    first: CANCEL_FIRST,
    changed: { ...CANCEL_FIRST, pending: [{ side: "R", flashed: true }], token: "tok-cancel-2" },
    changedFacts: [
      "舊號：50；新號：121",
      "新號 121：L 已完成、R 尚未完成",
      "新號 121 在 R 側有尚未確認的那一筆（已執行過燒錄指令），取消後會清掉",
      "取消後新號 121 作廢，兩側都不能再用這一號（L 側已用新號燒好；R 側有尚未確認的那一筆）",
      "舊號 50 已作廢，不會恢復；之後要重工時，以 50 或 121 為舊號都可以",
    ],
    afterDone: READY,
    doneMessage: "已取消重工（舊號 50、新號 121），新號 121 已作廢",
    refusal: { status: 409, error: "沒有進行中的重工" },
  },
  {
    name: "abandon",
    route: "**/api/serial-abandon",
    base: () => ({ ...READY(), pending: [pendingOf("L", 1021)] }),
    entry: "#abandonButtonL",
    trigger: (page) => page.locator("#abandonButtonL").click(),
    params: { side: "L" },
    first: ABANDON_FIRST,
    changed: { ...ABANDON_FIRST, otherDone: true, token: "tok-abandon-2" },
    changedFacts: [
      "放棄 L 側尚未確認的那一筆：流水號 1021（已執行過燒錄指令）",
      "流水號 1021 會整副作廢：L、R 兩側都不能再用這一號",
      "R 側的流水號 1021 已完成：那片已燒好的板子上的號會變成作廢的號，之後要重工",
    ],
    afterDone: () => ({ ...READY(), nextL: 1022 }),
    doneMessage: "已放棄 L 側的那一筆，流水號 1021 已作廢",
    refusal: { status: 409, error: "L 側沒有尚未確認的那一筆" },
  },
];

test.describe("serial rework, rework cancel and abandon", () => {
  test.use({ timezoneId: "Asia/Taipei" });

  test("rework banner: old, new, each side, guidance and a cancel entry; start rework is disabled", async ({ page }) => {
    await gotoApp(page, oneProject({ ...READY(), rework: REWORK }));

    const banner = page.locator("#reworkBanner");
    await expect(banner).toBeVisible();
    await expect(page.locator("#serialRework")).toHaveText("重工進行中：舊號 50，新號 121；新號 L 已完成、R 尚未完成");
    await expect(page.locator("#reworkOldStatus")).toHaveText("舊號 50 已作廢");
    await expect(page.locator("#reworkGuide")).toHaveText(
      "重工進行中只能燒這一副的板子，L、R 都燒成新號 121；請不要放上別的板子：晶片上讀得到別的流水號的板子會被擋下，空白板或讀不到紀錄的板子可能被燒成新號。要燒別的板子請先完成或取消這個重工。",
    );
    await expect(page.locator("#reworkCancelButton")).toBeEnabled();
    await expect(page.locator("#reworkCancelButton")).toHaveText("取消重工");
    await expect(page.locator("#reworkStartButton")).toBeDisabled();
    await shot(page, "1-rework-banner.png");
  });

  test("no rework: banner hidden and start rework enabled; a rework ending on a poll enables it again", async ({ page }) => {
    const state = await gotoApp(page, oneProject({ ...READY(), rework: { old: 7, new: 0, doneL: false, doneR: true } }));
    await expect(page.locator("#serialRework")).toHaveText("重工進行中：舊號 7，新號 0；新號 L 尚未完成、R 已完成");
    await expect(page.locator("#reworkOldStatus")).toHaveText("舊號 7 已作廢");
    await expect(page.locator("#reworkStartButton")).toBeDisabled();

    setSerials(state, "proj-a", READY());
    await expect(page.locator("#reworkBanner")).toBeHidden({ timeout: 8000 });
    await expect(page.locator("#reworkStartButton")).toBeEnabled();
    await expect(page.locator("#reworkCancelButton")).toBeHidden();
  });

  test("rework banner before either side is done: the old serial is voided once either side succeeds", async ({ page }) => {
    await gotoApp(page, oneProject({ ...READY(), rework: { old: 7, new: 1022, doneL: false, doneR: false } }));
    await expect(page.locator("#reworkOldStatus")).toHaveText("新號任一側燒錄成功後，舊號 7 就是作廢的號");
  });

  test("flash button: during a rework it names the rework new serial; without one it is unchanged", async ({ page }) => {
    const state = await gotoApp(page, oneProject({ ...READY(), nextL: 121, nextR: undefined, rework: { old: 50, new: 121, doneL: false, doneR: true } }));
    const flashButton = page.locator("#flashButton");
    await expect(flashButton).toHaveText("開始燒錄 L · 重工新號 121");
    await page.locator('.station[data-side="R"]').click();
    await expect(flashButton).toHaveText("開始燒錄 R");

    setSerials(state, "proj-a", READY());
    await expect(page.locator("#reworkBanner")).toBeHidden({ timeout: 8000 });
    await expect(flashButton).toHaveText("開始燒錄 R · 預定流水號 1020");
    await page.locator('.station[data-side="L"]').click();
    await expect(flashButton).toHaveText("開始燒錄 L · 預定流水號 1021");
  });

  test("start rework: Enter in the old serial input does nothing while a rework is in progress", async ({ page }) => {
    await gotoApp(page, oneProject({ ...READY(), rework: REWORK }));
    const requests: ActionRequest[] = [];
    await routeAction(page, "**/api/rework-start", [], requests);

    await page.locator("#reworkOldInput").fill("50");
    await page.locator("#reworkOldInput").press("Enter");
    await nextStatePoll(page);
    expect(requests).toHaveLength(0);
  });

  test("abandon entries: one per pending entry, labelled with the side and serial", async ({ page }) => {
    const state = await gotoApp(page, oneProject({ ...READY(), pending: [pendingOf("L", 1021), pendingOf("R", 0, false)] }));

    await expect(page.locator("#abandonButtonL")).toHaveText("放棄 L 側這一筆（流水號 1021）");
    await expect(page.locator("#abandonButtonR")).toHaveText("放棄 R 側這一筆（流水號 0）");
    await expect(page.locator("#abandonButtonL")).toBeEnabled();

    setSerials(state, "proj-a", { ...READY(), pending: [pendingOf("R", 1020)] });
    await expect(page.locator("#abandonButtonL")).toBeHidden({ timeout: 8000 });
    await expect(page.locator("#abandonButtonR")).toHaveText("放棄 R 側這一筆（流水號 1020）");

    setSerials(state, "proj-a", READY());
    await expect(page.locator("#serialPendingBlock")).toBeHidden({ timeout: 8000 });
    expect(await page.locator("#serialAbandon").evaluate((element) => getComputedStyle(element).display)).toBe("none");
  });

  const START_FACTS: { title: string; confirm: object; expected: string[]; shot?: string }[] = [
    {
      title: "L done, not void, not held",
      confirm: { old: 50, new: 121, oldDoneL: true, oldDoneR: false, oldVoid: false, oldHeld: false, oldUnrecorded: false, token: "t" },
      expected: [
        "舊號：50",
        "會配到的新號：121",
        "舊號 50 目前：L 已完成、R 沒有完成紀錄；沒有作廢",
        "開始重工後，這一副的 L、R 兩片都要重燒成新號 121；任一側用新號燒錄成功時，舊號 50 就作廢；在那之前取消重工，舊號不會作廢。重工進行中只能燒這一副的板子，也不能設定起始流水號",
      ],
      shot: "2-rework-start-confirm.png",
    },
    {
      title: "R done and void",
      confirm: { old: 50, new: 121, oldDoneL: false, oldDoneR: true, oldVoid: true, oldHeld: false, oldUnrecorded: false, token: "t" },
      expected: [
        "舊號：50",
        "會配到的新號：121",
        "舊號 50 目前：L 沒有完成紀錄、R 已完成；已作廢",
        "開始重工後，這一副的 L、R 兩片都要重燒成新號 121；舊號 50 已作廢，重工後仍是作廢的號。重工進行中只能燒這一副的板子，也不能設定起始流水號",
      ],
    },
    {
      title: "held",
      confirm: { old: 2003, new: 1022, oldDoneL: false, oldDoneR: false, oldVoid: false, oldHeld: true, oldUnrecorded: false, token: "t" },
      expected: [
        "舊號：2003",
        "會配到的新號：1022",
        "舊號 2003 目前：L 沒有完成紀錄、R 沒有完成紀錄；沒有作廢",
        "舊號 2003 在保留清單：某一側曾從晶片上讀到這一號，還沒有燒錄成功；重工後那片板子同樣燒成新號",
        "開始重工後，這一副的 L、R 兩片都要重燒成新號 1022；任一側用新號燒錄成功時，舊號 2003 就作廢；在那之前取消重工，舊號不會作廢。重工進行中只能燒這一副的板子，也不能設定起始流水號",
      ],
    },
    {
      title: "unrecorded, with old serial 0",
      confirm: { old: 0, new: 1022, oldDoneL: false, oldDoneR: false, oldVoid: false, oldHeld: false, oldUnrecorded: true, token: "t" },
      expected: [
        "舊號：0",
        "會配到的新號：1022",
        "本工站沒有流水號 0 的紀錄（兩側都沒有完成、沒有作廢，也不在保留清單），請確認板子上真的是這個號",
        "開始重工後，這一副的 L、R 兩片都要重燒成新號 1022；任一側用新號燒錄成功時，舊號 0 就作廢；在那之前取消重工，舊號不會作廢。重工進行中只能燒這一副的板子，也不能設定起始流水號",
      ],
      shot: "3-rework-start-confirm-unrecorded.png",
    },
  ];

  for (const item of START_FACTS) {
    test(`start rework confirm: ${item.title}`, async ({ page }) => {
      await gotoApp(page, oneProject(READY()));
      const requests: ActionRequest[] = [];
      await routeAction(page, "**/api/rework-start", [{ body: confirmBody(item.confirm) }], requests);

      await startRework(page, String((item.confirm as { old: number }).old));
      await expect(confirmBox(page)).toBeVisible();
      await expect(page.locator("#serialConfirmTitle")).toHaveText("開始重工前請確認");
      await expect(page.locator("#serialConfirmButton")).toHaveText("確認開始重工");
      await expect(facts(page)).toHaveText(item.expected);
      await expect(page.locator("#serialConfirmChanged")).toBeHidden();
      if (item.shot) await shot(page, item.shot);
    });
  }

  test("start rework: the old serial is normalized like the start serial, and bad input is not sent", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const requests: ActionRequest[] = [];
    await routeAction(
      page,
      "**/api/rework-start",
      [{ body: confirmBody({ ...START_FIRST, old: 7 }) }, { body: confirmBody({ ...START_FIRST, old: 0 }) }],
      requests,
    );

    for (const value of ["", "12a", "-1", "1.5", "１２"]) {
      await startRework(page, value);
      await expect(message(page)).toHaveText("舊號必須是十進位的 0 以上整數，請重新輸入");
    }
    expect(requests).toHaveLength(0);

    await startRework(page, " 007 ");
    await expect(facts(page).first()).toHaveText("舊號：7");
    expect(formField(requests[0].body, "old")).toBe("7");
    await startRework(page, "000");
    await expect(facts(page).first()).toHaveText("舊號：0");
    expect(formField(requests[1].body, "old")).toBe("0");
  });

  const CANCEL_FACTS: { title: string; confirm: object; expected: string[]; shot?: string }[] = [
    {
      title: "nothing done, no pending, new not voided",
      confirm: { old: 50, new: 121, doneL: false, doneR: false, voidsNew: false, oldVoid: false, token: "t" },
      expected: [
        "舊號：50；新號：121",
        "新號 121：L 尚未完成、R 尚未完成",
        "新號 121 兩側都沒有完成，也沒有尚未確認的那一筆：取消後只移除這個重工，新號不作廢，之後可能配給別的板子",
        "舊號 50 沒有作廢，取消後維持原狀",
      ],
    },
    {
      title: "nothing done, new not voided, old already void",
      confirm: { old: 50, new: 121, doneL: false, doneR: false, voidsNew: false, oldVoid: true, token: "t" },
      expected: [
        "舊號：50；新號：121",
        "新號 121：L 尚未完成、R 尚未完成",
        "新號 121 兩側都沒有完成，也沒有尚未確認的那一筆：取消後只移除這個重工，新號不作廢，之後可能配給別的板子",
        "舊號 50 已作廢，取消重工後不會恢復",
      ],
    },
    {
      title: "L done, new voided, old void",
      confirm: { old: 50, new: 121, doneL: true, doneR: false, voidsNew: true, oldVoid: true, token: "t" },
      expected: [
        "舊號：50；新號：121",
        "新號 121：L 已完成、R 尚未完成",
        "取消後新號 121 作廢，兩側都不能再用這一號（L 側已用新號燒好）",
        "舊號 50 已作廢，不會恢復；之後要重工時，以 50 或 121 為舊號都可以",
      ],
      shot: "4-rework-cancel-confirm.png",
    },
    {
      title: "pending L flashed, new voided, old not void",
      confirm: { old: 50, new: 121, doneL: false, doneR: false, pending: [{ side: "L", flashed: true }], voidsNew: true, oldVoid: false, token: "t" },
      expected: [
        "舊號：50；新號：121",
        "新號 121：L 尚未完成、R 尚未完成",
        "新號 121 在 L 側有尚未確認的那一筆（已執行過燒錄指令），取消後會清掉",
        "取消後新號 121 作廢，兩側都不能再用這一號（L 側有尚未確認的那一筆）",
        "舊號 50 沒有作廢；新號 121 作廢後，這一副的兩片板子要再用時，請以舊號 50 開始重工（以 121 為舊號會被拒）",
      ],
      shot: "4b-rework-cancel-confirm-old-live.png",
    },
    {
      title: "R done, new voided, old void",
      confirm: { old: 50, new: 121, doneL: false, doneR: true, voidsNew: true, oldVoid: true, token: "t" },
      expected: [
        "舊號：50；新號：121",
        "新號 121：L 尚未完成、R 已完成",
        "取消後新號 121 作廢，兩側都不能再用這一號（R 側已用新號燒好）",
        "舊號 50 已作廢，不會恢復；之後要重工時，以 50 或 121 為舊號都可以",
      ],
    },
    {
      title: "L done and pending R not flashed",
      confirm: { old: 50, new: 121, doneL: true, doneR: false, pending: [{ side: "R", flashed: false }], voidsNew: true, oldVoid: true, token: "t" },
      expected: [
        "舊號：50；新號：121",
        "新號 121：L 已完成、R 尚未完成",
        "新號 121 在 R 側有尚未確認的那一筆（沒有執行過燒錄指令），取消後會清掉",
        "取消後新號 121 作廢，兩側都不能再用這一號（L 側已用新號燒好；R 側有尚未確認的那一筆，雖然沒有執行過燒錄指令，板子上仍可能已是新號）",
        "舊號 50 已作廢，不會恢復；之後要重工時，以 50 或 121 為舊號都可以",
      ],
    },
  ];

  for (const item of CANCEL_FACTS) {
    test(`cancel rework confirm: ${item.title}`, async ({ page }) => {
      await gotoApp(page, oneProject({ ...READY(), rework: REWORK }));
      const requests: ActionRequest[] = [];
      await routeAction(page, "**/api/rework-cancel", [{ body: confirmBody(item.confirm) }], requests);

      await page.locator("#reworkCancelButton").click();
      await expect(confirmBox(page)).toBeVisible();
      await expect(page.locator("#serialConfirmTitle")).toHaveText("取消重工前請確認");
      await expect(page.locator("#serialConfirmButton")).toHaveText("確認取消重工");
      await expect(page.locator("#serialCancelButton")).toHaveText("不取消");
      await expect(facts(page)).toHaveText(item.expected);
      if (item.shot) await shot(page, item.shot);
    });
  }

  const ABANDON_FACTS: { title: string; pending: SerialPending[]; rework?: Rework; side: Side; confirm: object; expected: string[]; shot?: string }[] = [
    {
      title: "flashed, nothing on the other side",
      pending: [pendingOf("L", 1021)],
      side: "L",
      confirm: { side: "L", serial: 1021, flashed: true, cancelsRework: false, otherPending: false, otherFlashed: false, otherDone: false, token: "t" },
      expected: ["放棄 L 側尚未確認的那一筆：流水號 1021（已執行過燒錄指令）", "流水號 1021 會整副作廢：L、R 兩側都不能再用這一號"],
    },
    {
      title: "not flashed, the other side pending and flashed",
      pending: [pendingOf("L", 1020), pendingOf("R", 1020, false)],
      side: "R",
      confirm: { side: "R", serial: 1020, flashed: false, cancelsRework: false, otherPending: true, otherFlashed: true, otherDone: false, token: "t" },
      expected: [
        "放棄 R 側尚未確認的那一筆：流水號 1020（沒有執行過燒錄指令）",
        "流水號 1020 會整副作廢：L、R 兩側都不能再用這一號",
        "L 側同一號尚未確認的那一筆（已執行過燒錄指令）會一併清掉",
      ],
    },
    {
      title: "the other side already done",
      pending: [pendingOf("L", 1021)],
      side: "L",
      confirm: { side: "L", serial: 1021, flashed: true, cancelsRework: false, otherPending: false, otherFlashed: false, otherDone: true, token: "t" },
      expected: [
        "放棄 L 側尚未確認的那一筆：流水號 1021（已執行過燒錄指令）",
        "流水號 1021 會整副作廢：L、R 兩側都不能再用這一號",
        "R 側的流水號 1021 已完成：那片已燒好的板子上的號會變成作廢的號，之後要重工",
      ],
      shot: "5-abandon-confirm-other-done.png",
    },
    {
      title: "the new serial of a rework whose old serial is not void, the other side pending and not flashed",
      pending: [pendingOf("L", 121), pendingOf("R", 121, false)],
      rework: { old: 50, new: 121, doneL: false, doneR: false },
      side: "L",
      confirm: {
        side: "L", serial: 121, flashed: true, cancelsRework: true, reworkOld: 50, reworkOldVoid: false,
        otherPending: true, otherFlashed: false, otherDone: false, token: "t",
      },
      expected: [
        "放棄 L 側尚未確認的那一筆：流水號 121（已執行過燒錄指令）",
        "流水號 121 會整副作廢：L、R 兩側都不能再用這一號",
        "R 側同一號尚未確認的那一筆（沒有執行過燒錄指令）會一併清掉",
        "流水號 121 是重工的新號：放棄這一筆等同取消重工並作廢新號",
        "舊號 50 沒有作廢；新號 121 作廢後，這一副的兩片板子要再用時，請以舊號 50 開始重工（以 121 為舊號會被拒）",
      ],
      shot: "6-abandon-confirm-cancels-rework.png",
    },
    {
      title: "the new serial of a rework whose old serial 0 is void, the other side done",
      pending: [pendingOf("R", 121, false)],
      rework: { old: 0, new: 121, doneL: true, doneR: false },
      side: "R",
      confirm: {
        side: "R", serial: 121, flashed: false, cancelsRework: true, reworkOld: 0, reworkOldVoid: true,
        otherPending: false, otherFlashed: false, otherDone: true, token: "t",
      },
      expected: [
        "放棄 R 側尚未確認的那一筆：流水號 121（沒有執行過燒錄指令）",
        "流水號 121 會整副作廢：L、R 兩側都不能再用這一號",
        "L 側的流水號 121 已完成：那片已燒好的板子上的號會變成作廢的號，之後要重工",
        "流水號 121 是重工的新號：放棄這一筆等同取消重工並作廢新號",
        "舊號 0 已作廢，不會恢復；之後要重工時，以 0 或 121 為舊號都可以",
      ],
    },
  ];

  for (const item of ABANDON_FACTS) {
    test(`abandon confirm: ${item.title}`, async ({ page }) => {
      await gotoApp(page, oneProject({ ...READY(), pending: item.pending, rework: item.rework }));
      const requests: ActionRequest[] = [];
      await routeAction(page, "**/api/serial-abandon", [{ body: confirmBody(item.confirm) }], requests);

      await page.locator(`#abandonButton${item.side}`).click();
      await expect(confirmBox(page)).toBeVisible();
      await expect(page.locator("#serialConfirmTitle")).toHaveText("放棄這一筆前請確認");
      await expect(page.locator("#serialConfirmButton")).toHaveText("確認放棄");
      await expect(facts(page)).toHaveText(item.expected);
      expect(formField(requests[0].body, "side")).toBe(item.side);
      if (item.shot) await shot(page, item.shot);
    });
  }

  test("abandon of a rework new serial: the done message says the rework was cancelled", async ({ page }) => {
    await gotoApp(page, oneProject({ ...READY(), pending: [pendingOf("L", 121)], rework: { old: 50, new: 121, doneL: false, doneR: false } }));
    const requests: ActionRequest[] = [];
    const confirm = {
      side: "L", serial: 121, flashed: true, cancelsRework: true, reworkOld: 50, reworkOldVoid: false,
      otherPending: false, otherFlashed: false, otherDone: false, token: "tok-r",
    };
    await routeAction(page, "**/api/serial-abandon", [{ body: confirmBody(confirm) }, { body: doneBody(READY()) }], requests);

    await page.locator("#abandonButtonL").click();
    await page.locator("#serialConfirmButton").click();
    await expect(message(page)).toHaveText("已放棄 L 側的那一筆，流水號 121 已作廢，重工已取消");
    await expect(page.locator("#reworkBanner")).toBeHidden();
    expect(formField(requests[1].body, "confirm")).toBe("tok-r");
  });

  const STALE: { title: string; route: string; base: Serials; trigger: (page: Page) => Promise<void>; first: object; changed: (serials: Serials) => Serials }[] = [
    {
      title: "abandon: the pending entry of that side is gone",
      route: "**/api/serial-abandon",
      base: { ...READY(), pending: [pendingOf("L", 1021)] },
      trigger: (page) => page.locator("#abandonButtonL").click(),
      first: ABANDON_FIRST,
      changed: () => READY(),
    },
    {
      title: "abandon: the pending serial of that side changed",
      route: "**/api/serial-abandon",
      base: { ...READY(), pending: [pendingOf("L", 1021)] },
      trigger: (page) => page.locator("#abandonButtonL").click(),
      first: ABANDON_FIRST,
      changed: () => ({ ...READY(), pending: [pendingOf("L", 1022)] }),
    },
    {
      title: "rework cancel: the rework is gone",
      route: "**/api/rework-cancel",
      base: { ...READY(), rework: REWORK },
      trigger: (page) => page.locator("#reworkCancelButton").click(),
      first: CANCEL_FIRST,
      changed: () => READY(),
    },
    {
      title: "rework start: a rework has started",
      route: "**/api/rework-start",
      base: READY(),
      trigger: (page) => startRework(page, "50"),
      first: START_FIRST,
      changed: () => ({ ...READY(), rework: { old: 50, new: 121, doneL: false, doneR: false } }),
    },
    {
      title: "rework start: the ledger has a problem, and the confirm stays closed after it clears",
      route: "**/api/rework-start",
      base: READY(),
      trigger: (page) => startRework(page, "50"),
      first: START_FIRST,
      changed: () => ({ ready: false, limit: 99999, problem: "配號紀錄檔內容無效，請聯絡工程人員" }),
    },
  ];

  for (const item of STALE) {
    test(`a stale confirm closes on a poll: ${item.title}`, async ({ page }) => {
      const state = await gotoApp(page, oneProject(item.base));
      const requests: ActionRequest[] = [];
      await routeAction(page, item.route, [{ body: confirmBody(item.first) }], requests);

      await item.trigger(page);
      await expect(confirmBox(page)).toBeVisible();
      setSerials(state, "proj-a", item.changed(item.base));
      await expect(confirmBox(page)).toBeHidden({ timeout: 8000 });
      setSerials(state, "proj-a", item.base);
      await nextStatePoll(page);
      await expect(page.locator("#serialBody")).toBeVisible();
      await expect(confirmBox(page)).toBeHidden();
      expect(requests).toHaveLength(1);
    });
  }

  test("a confirm stays open on a poll when its facts still apply", async ({ page }) => {
    const state = await gotoApp(page, oneProject({ ...READY(), pending: [pendingOf("L", 1021)] }));
    const requests: ActionRequest[] = [];
    await routeAction(page, "**/api/serial-abandon", [{ body: confirmBody(ABANDON_FIRST) }], requests);

    await page.locator("#abandonButtonL").click();
    await expect(confirmBox(page)).toBeVisible();
    setSerials(state, "proj-a", { ...READY(), nextR: 1030, pending: [pendingOf("L", 1021), pendingOf("R", 1020)] });
    await expect(page.locator("#serialNextR")).toHaveText("1030", { timeout: 8000 });
    await expect(confirmBox(page)).toBeVisible();
  });

  for (const action of ACTIONS) {
    test(`${action.name}: confirming resends the same project and fields with the token, and done updates the panel`, async ({ page }) => {
      const state = await gotoApp(page, oneProject(action.base()));
      const requests: ActionRequest[] = [];
      const after = action.afterDone();
      await routeAction(page, action.route, [{ body: confirmBody(action.changed) }, { body: doneBody(after) }], requests, undefined, (index) => {
        if (index === 1) setSerials(state, "proj-a", after);
      });

      await action.trigger(page);
      await expect(confirmBox(page)).toBeVisible();
      await nextStatePoll(page);
      await expect(confirmBox(page)).toBeVisible();
      await page.locator("#serialConfirmButton").click();

      await expect(confirmBox(page)).toBeHidden();
      await expect(message(page)).toHaveText(action.doneMessage);
      await expect(page.locator(".log-line.success", { hasText: action.doneMessage })).toHaveCount(1);
      expect(requests).toHaveLength(2);
      for (const [index, token] of [[0, ""], [1, (action.changed as { token: string }).token]] as const) {
        const body = requests[index].body;
        expect(formFieldNames(body)).toEqual(["project", ...Object.keys(action.params), "confirm"]);
        expect(formField(body, "project")).toBe("proj-a");
        for (const [name, value] of Object.entries(action.params)) expect(formField(body, name)).toBe(value);
        expect(formField(body, "confirm")).toBe(token);
        expect(requests[index].token).toBe("playwright");
      }
      if (after.rework) {
        await expect(page.locator("#serialRework")).toHaveText(
          `重工進行中：舊號 ${after.rework.old}，新號 ${after.rework.new}；新號 L 尚未完成、R 尚未完成`,
        );
      } else {
        await expect(page.locator("#reworkBanner")).toBeHidden();
      }
      await expect(page.locator("#serialPendingBlock")).toBeHidden();
      await expect(page.locator("#serialNextL")).toHaveText(String(after.nextL));
    });

    test(`${action.name}: cancelling the confirm sends no second request`, async ({ page }) => {
      await gotoApp(page, oneProject(action.base()));
      const requests: ActionRequest[] = [];
      await routeAction(page, action.route, [{ body: confirmBody(action.first) }], requests);

      await action.trigger(page);
      await expect(confirmBox(page)).toBeVisible();
      await page.locator("#serialCancelButton").click();
      await expect(confirmBox(page)).toBeHidden();
      await nextStatePoll(page);
      expect(requests).toHaveLength(1);
    });

    test(`${action.name}: facts changed during confirm ask again with the new facts`, async ({ page }) => {
      await gotoApp(page, oneProject(action.base()));
      const requests: ActionRequest[] = [];
      const changedToken = (action.changed as { token: string }).token;
      await routeAction(
        page,
        action.route,
        [{ body: confirmBody(action.first) }, { body: confirmBody(action.changed) }, { body: doneBody(action.afterDone()) }],
        requests,
      );

      await action.trigger(page);
      await expect(page.locator("#serialConfirmChanged")).toBeHidden();
      await page.locator("#serialConfirmButton").click();
      await expect(page.locator("#serialConfirmChanged")).toBeVisible();
      await expect(facts(page)).toHaveText(action.changedFacts);
      expect(formField(requests[1].body, "confirm")).toBe((action.first as { token: string }).token);

      await page.locator("#serialConfirmButton").click();
      await expect(confirmBox(page)).toBeHidden();
      expect(requests).toHaveLength(3);
      expect(formField(requests[2].body, "confirm")).toBe(changedToken);
      for (const [name, value] of Object.entries(action.params)) expect(formField(requests[2].body, name)).toBe(value);
    });

    test(`${action.name}: a refusal shows the server message, closes the confirm and keeps the panel`, async ({ page }) => {
      await gotoApp(page, oneProject(action.base()));
      const requests: ActionRequest[] = [];
      await routeAction(page, action.route, [{ body: confirmBody(action.first) }, action.refusal], requests);

      await action.trigger(page);
      await page.locator("#serialConfirmButton").click();
      await expect(message(page)).toHaveText(action.refusal.error);
      await expect(message(page)).toHaveClass("serial-error");
      await expect(page.locator(".log-line.error", { hasText: action.refusal.error })).toHaveCount(1);
      await expect(confirmBox(page)).toBeHidden();
      await expect(page.locator("#serialStart")).toHaveText("1000");
    });

    test(`${action.name}: a 400 on the first request shows the server message and opens no confirm`, async ({ page }) => {
      await gotoApp(page, oneProject(action.base()));
      const requests: ActionRequest[] = [];
      const error = "此專案沒有裝置識別設定，不使用流水號";
      await routeAction(page, action.route, [{ status: 400, error }], requests);

      await action.trigger(page);
      await expect(message(page)).toHaveText(error);
      await expect(message(page)).toHaveClass("serial-error");
      await expect(confirmBox(page)).toBeHidden();
      expect(requests).toHaveLength(1);
    });

    test(`${action.name}: the entry is disabled while the backend is busy`, async ({ page }) => {
      const state = await gotoApp(page, { ...oneProject(action.base()), busy: true });
      await expect(page.locator(action.entry)).toBeDisabled();
      state.busy = false;
      await expect(page.locator(action.entry)).toBeEnabled({ timeout: 8000 });

      const requests: ActionRequest[] = [];
      await routeAction(page, action.route, [{ body: confirmBody(action.first) }], requests);
      await action.trigger(page);
      await expect(page.locator("#serialConfirmButton")).toBeEnabled();
      state.busy = true;
      await expect(page.locator("#serialConfirmButton")).toBeDisabled({ timeout: 8000 });
      await expect(page.locator(action.entry)).toBeDisabled();
    });

    test(`${action.name}: entries, confirm and cancel are disabled while the request is in flight`, async ({ page }) => {
      await gotoApp(page, oneProject(action.base()));
      const gate = makeGate();
      const requests: ActionRequest[] = [];
      await page.route(action.route, async (route) => {
        requests.push({ body: route.request().postData(), token: undefined });
        if (requests.length === 2) await gate.opened;
        const body = requests.length === 1 ? confirmBody(action.changed) : doneBody(action.afterDone());
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(body) });
      });

      await action.trigger(page);
      await expect(page.locator("#serialCancelButton")).toBeEnabled();
      await page.locator("#serialConfirmButton").click();
      await expect.poll(() => requests.length).toBe(2);
      await expect(page.locator("#serialCancelButton")).toBeDisabled();
      await expect(page.locator("#serialConfirmButton")).toBeDisabled();
      await expect(page.locator(action.entry)).toBeDisabled();
      await expect(page.locator("#serialStartButton")).toBeDisabled();
      gate.open();
      await expect(message(page)).toHaveText(action.doneMessage);
    });

    test(`${action.name}: an open confirm closes when switching project`, async ({ page }) => {
      await gotoApp(page, twoProjects(action.base()));
      await tab(page, "proj-a").click();
      const requests: ActionRequest[] = [];
      await routeAction(page, action.route, [{ body: confirmBody(action.first) }], requests);

      await action.trigger(page);
      await expect(confirmBox(page)).toBeVisible();
      await tab(page, "proj-b").click();
      await expect(confirmBox(page)).toBeHidden();
      await tab(page, "proj-a").click();
      await expect(confirmBox(page)).toBeHidden();
      expect(requests).toHaveLength(1);
    });

    // A state poll already in flight when the request starts clears busy early,
    // which is the only way the tabs can be clicked while the request is open.
    for (const late of ["confirm", "error"] as const) {
      test(`${action.name}: a ${late} that comes back after switching project is not shown`, async ({ page }) => {
        await gotoApp(page, twoProjects(action.base()));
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
        const actionGate = makeGate();
        const requests: ActionRequest[] = [];
        await routeAction(
          page,
          action.route,
          [late === "confirm" ? { body: confirmBody(action.first) } : action.refusal],
          requests,
          actionGate.opened,
        );

        await page.waitForRequest((request) => request.url().endsWith("/api/state"), { timeout: 8000 });
        await action.trigger(page);
        await expect.poll(() => requests.length).toBe(1);
        await expect(tab(page, "proj-b")).toBeDisabled();
        pollGate.open();
        await expect(tab(page, "proj-b")).toBeEnabled();
        await tab(page, "proj-b").click();
        actionGate.open();
        await expect(page.locator("#serialStartButton")).toBeEnabled();
        expect(await confirmBox(page).isHidden()).toBe(true);
        expect(await message(page).isHidden()).toBe(true);
        await tab(page, "proj-a").click();
        expect(await confirmBox(page).isHidden()).toBe(true);
        expect(await message(page).isHidden()).toBe(true);
      });
    }

    test(`${action.name}: a done that comes back after switching project keeps the inputs and shows no message there`, async ({ page }) => {
      await gotoApp(page, twoProjects(action.base()));
      await tab(page, "proj-a").click();
      const actionGate = makeGate();
      const requests: ActionRequest[] = [];
      const doneState = defaultState(twoProjects(action.afterDone()));
      await page.route(action.route, async (route) => {
        requests.push({ body: route.request().postData(), token: undefined });
        if (requests.length === 2) await actionGate.opened;
        const body = requests.length === 1 ? confirmBody(action.changed) : { status: "done", state: doneState };
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(body) });
      });
      await action.trigger(page);
      await expect(confirmBox(page)).toBeVisible();

      const pollGate = makeGate();
      let holdPoll = true;
      await page.route(STATE_ROUTE, async (route) => {
        if (holdPoll) {
          holdPoll = false;
          await pollGate.opened;
        }
        await route.fallback();
      });
      await page.waitForRequest((request) => request.url().endsWith("/api/state"), { timeout: 8000 });
      await page.locator("#serialConfirmButton").click();
      await expect.poll(() => requests.length).toBe(2);
      pollGate.open();
      await expect(tab(page, "proj-b")).toBeEnabled();
      await tab(page, "proj-b").click();
      await page.locator("#reworkOldInput").fill("77");
      await page.locator("#serialStartInput").fill("88");
      actionGate.open();

      await expect(page.locator(".log-line.success", { hasText: action.doneMessage })).toHaveCount(1);
      await expect(page.locator("#serialStartButton")).toBeEnabled();
      await expect(page.locator("#reworkOldInput")).toHaveValue("77");
      await expect(page.locator("#serialStartInput")).toHaveValue("88");
      expect(await message(page).isHidden()).toBe(true);
      await tab(page, "proj-a").click();
      expect(await message(page).isHidden()).toBe(true);
    });
  }

  test("start rework: refusals from the server are shown as sent", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const refusals = [
      { status: 400, error: "舊流水號超出上限 99999" },
      { status: 409, error: "重工進行中（舊號 50、新號 121），同時只能有一個重工；請先完成或取消這一個" },
      { status: 409, error: "尚未設定起始流水號，請先設定後再開始重工" },
      { status: 409, error: "流水號已用盡（上限 99999），無法配發重工的新號" },
      { status: 409, error: "流水號 6 是重工 4 時配的新號，而 4 又是重工 2 時配的新號，請以 2 為舊號開始重工" },
    ];
    const requests: ActionRequest[] = [];
    await routeAction(page, "**/api/rework-start", refusals, requests);

    for (const [index, refusal] of refusals.entries()) {
      await startRework(page, "6");
      await expect(message(page)).toHaveText(refusal.error);
      await expect(message(page)).toHaveClass("serial-error");
      expect(requests).toHaveLength(index + 1);
    }
    await expect(confirmBox(page)).toBeHidden();
    await expect(page.locator("#reworkOldInput")).toHaveValue("6");
  });

  test("start rework: editing the old serial closes its confirm, editing the start serial does not", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    const requests: ActionRequest[] = [];
    await routeAction(page, "**/api/rework-start", [{ body: confirmBody(START_FIRST) }, { body: confirmBody(START_FIRST) }], requests);

    await startRework(page, "50");
    await expect(confirmBox(page)).toBeVisible();
    await page.locator("#serialStartInput").fill("9");
    await expect(confirmBox(page)).toBeVisible();
    await page.locator("#reworkOldInput").fill("51");
    await expect(confirmBox(page)).toBeHidden();
    expect(requests).toHaveLength(1);
  });

  test("only one confirm at a time: opening another action replaces the open one, and confirming sends to the new action", async ({ page }) => {
    await gotoApp(page, oneProject({ ...READY(), pending: [pendingOf("L", 1021)] }));
    const startRequests: ActionRequest[] = [];
    const reworkRequests: ActionRequest[] = [];
    const abandonRequests: ActionRequest[] = [];
    await routeAction(page, "**/api/serial-start", [{ body: confirmBody({ start: 5, skip: { count: 1, first: 1000, last: 1000 }, token: "tok-s" }) }], startRequests);
    await routeAction(page, "**/api/rework-start", [{ body: confirmBody(START_FIRST) }], reworkRequests);
    await routeAction(page, "**/api/serial-abandon", [{ body: confirmBody(ABANDON_FIRST) }, { body: doneBody(READY()) }], abandonRequests);

    await page.locator("#serialStartInput").fill("5");
    await page.locator("#serialStartButton").click();
    await expect(page.locator("#serialConfirmTitle")).toHaveText("變更起始流水號前請確認");
    await expect(page.locator("#serialConfirmButton")).toHaveText("確認變更");

    await startRework(page, "50");
    await expect(page.locator("#serialConfirmTitle")).toHaveText("開始重工前請確認");
    await expect(page.locator(".serial-confirm:visible")).toHaveCount(1);

    await page.locator("#abandonButtonL").click();
    await expect(page.locator("#serialConfirmTitle")).toHaveText("放棄這一筆前請確認");
    await expect(facts(page)).toHaveText(["放棄 L 側尚未確認的那一筆：流水號 1021（已執行過燒錄指令）", "流水號 1021 會整副作廢：L、R 兩側都不能再用這一號"]);
    await expect(page.locator("#serialConfirmChanged")).toBeHidden();
    await page.locator("#serialConfirmButton").click();

    await expect(message(page)).toHaveText("已放棄 L 側的那一筆，流水號 1021 已作廢");
    expect(startRequests).toHaveLength(1);
    expect(reworkRequests).toHaveLength(1);
    expect(abandonRequests).toHaveLength(2);
    expect(formField(reworkRequests[0].body, "confirm")).toBe("");
    expect(formField(abandonRequests[0].body, "confirm")).toBe("");
    expect(formField(abandonRequests[1].body, "confirm")).toBe("tok-abandon-1");
  });

  test("offline: every entry is disabled", async ({ page }) => {
    await gotoApp(page, oneProject({ ...READY(), pending: [pendingOf("L", 1021)], rework: REWORK }));
    await expect(page.locator("#reworkCancelButton")).toBeEnabled();
    await expect(page.locator("#abandonButtonL")).toBeEnabled();

    await page.unroute(STATE_ROUTE);
    await page.route(STATE_ROUTE, (route) => route.abort());
    await expect(page.locator("#reworkCancelButton")).toBeDisabled({ timeout: 8000 });
    await expect(page.locator("#abandonButtonL")).toBeDisabled();
    await expect(page.locator("#serialStartButton")).toBeDisabled();
    await expect(page.locator("#reworkStartButton")).toBeDisabled();
  });

  test("start rework offline: the entry is disabled with no rework in progress", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    await expect(page.locator("#reworkStartButton")).toBeEnabled();
    await page.unroute(STATE_ROUTE);
    await page.route(STATE_ROUTE, (route) => route.abort());
    await expect(page.locator("#reworkStartButton")).toBeDisabled({ timeout: 8000 });
  });

  test("server strings are shown as plain text", async ({ page }) => {
    await gotoApp(page, oneProject({ ...READY(), pending: [pendingOf("L", 1021)] }));
    const requests: ActionRequest[] = [];
    const error = "<b>L</b> 側沒有尚未確認的那一筆";
    await routeAction(page, "**/api/serial-abandon", [{ body: confirmBody({ ...ABANDON_FIRST, side: "<i>L</i>" }) }, { status: 409, error }], requests);

    await page.locator("#abandonButtonL").click();
    await expect(facts(page).first()).toHaveText("放棄 <i>L</i> 側尚未確認的那一筆：流水號 1021（已執行過燒錄指令）");
    await expect(page.locator("#serialConfirmFacts i")).toHaveCount(0);
    await page.locator("#serialConfirmButton").click();
    await expect(message(page)).toHaveText(error);
    await expect(page.locator("#serialStartMessage b")).toHaveCount(0);
  });

  test("a flash refused for a void serial shows the whole guidance in the log; nothing is filled in", async ({ page }) => {
    await gotoApp(page, oneProject(READY()));
    await page.route(INSPECT_ROUTE, (route) =>
      route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ status: "disabled", side: "", message: "", identityStatus: "shared" }) }),
    );
    const guidance = "板子上的流水號 1004 已作廢（重工 1002 時配的新號；重工改配 1030），未燒錄；這片板子要再用，請以 1002 為舊號開始重工";
    await page.route(FLASH_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/x-ndjson; charset=utf-8",
        body: ndjson([{ level: "error", message: guidance, done: true, success: false, state: defaultState(oneProject(READY())) }]),
      }),
    );
    const inspected = page.waitForResponse((response) => response.url().endsWith("/api/inspect"));
    await page.setInputFiles("#firmware", firmwareFile("shared.hex"));
    await inspected;
    await page.locator("#flashButton").click();

    const line = page.locator(".log-line.error", { hasText: "已作廢" });
    await expect(line).toHaveText(guidance);
    await expect(line).toBeVisible();
    await expect(page.locator("#reworkOldInput")).toHaveValue("");
    await expect(panel(page)).toBeVisible();
  });
});
