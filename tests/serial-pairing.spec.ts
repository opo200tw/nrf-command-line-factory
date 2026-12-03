import { test, expect, Page, Request, Route } from "@playwright/test";
import fs from "node:fs";
import path from "node:path";
import { gotoApp, makeGate, projectState, AppState, ProjectState, STATE_ROUTE } from "./helpers";

// Every serial and project here is made up.

const isPairing = (url: URL) => url.pathname === "/api/serial-pairing";

type Serials = { ready: boolean; start?: number; limit: number; nextL?: number; nextR?: number; problem?: string };
type Exception = {
  from: number;
  to: number;
  status: string;
  replacements?: number[];
  chip?: string;
  otherSideUnfinished?: boolean;
};

const READY = (): Serials => ({ ready: true, start: 100, limit: 99999, nextL: 131, nextR: 130 });

const NOTES = [
  "同一個流水號的同一側不會配出第二次，所以配號紀錄內沒有重複：這是配號時擋下的，不是事後偵測的；實體上的重複程式看不到。",
  "重燒已完成的板子不改配號紀錄，所以成對核對與匯出看不到重燒，只有記錄檔有。",
];

const EXCEPTIONS: Exception[] = [
  { from: 104, to: 104, status: "void", replacements: [131, 140] },
  { from: 105, to: 105, status: "void" },
  { from: 110, to: 110, status: "onlyL", otherSideUnfinished: true },
  { from: 111, to: 111, status: "onlyR" },
  { from: 112, to: 112, status: "paired", chip: "LR" },
  { from: 113, to: 113, status: "onlyL", chip: "L" },
  { from: 114, to: 114, status: "onlyR", otherSideUnfinished: true },
  { from: 115, to: 115, status: "paired", chip: "R" },
  { from: 116, to: 116, status: "void", replacements: [141], chip: "L" },
  { from: 120, to: 129, status: "missing" },
  { from: 130, to: 130, status: "unfinished" },
];

const rangeLine = (from: number, to: number) =>
  new RegExp(`^核對範圍：${from} 到 ${to}（\\d{2}:\\d{2}:\\d{2} 的配號紀錄）$`);

const SUMMARY = { paired: 18, onlyL: 2, onlyR: 1, missing: 10, void: 2, unfinished: 1 };

function report(overrides: Record<string, unknown> = {}) {
  return { from: 100, to: 133, summary: SUMMARY, exceptions: EXCEPTIONS, notes: NOTES, ...overrides };
}

function serialProject(id: string, name: string, serials?: Serials): ProjectState {
  const project = projectState(id, name) as ProjectState & { serials?: Serials };
  if (serials) project.serials = serials;
  return project;
}

function oneProject(serials?: Serials, id = "proj-a"): Partial<AppState> {
  return { projects: [serialProject(id, "專案甲", serials)] };
}

function twoProjects(): Partial<AppState> {
  return { projects: [serialProject("proj-a", "專案甲", READY()), serialProject("proj-b", "專案乙", READY())] };
}

type Answer =
  | { json: object; gate?: Promise<void> }
  | { status: number; error: string; gate?: Promise<void> }
  | { csv: Buffer; headers?: Record<string, string>; gate?: Promise<void> }
  | { raw: string; status: number; contentType: string; gate?: Promise<void> }
  | { abort: true; gate?: Promise<void> };

type Seen = { url: URL; token: string | undefined };

async function routePairing(page: Page, answers: Answer[], seen: Seen[] = []) {
  await page.route(isPairing, async (route: Route) => {
    const request: Request = route.request();
    const index = seen.length;
    seen.push({ url: new URL(request.url()), token: request.headers()["x-nrf-factory-token"] });
    const answer = answers[index];
    if (answer?.gate) await answer.gate;
    if (!answer) {
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "unexpected" }) });
    } else if ("json" in answer) {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(answer.json) });
    } else if ("csv" in answer) {
      await route.fulfill({
        status: 200,
        headers: { "content-type": "text/csv; charset=utf-8", ...answer.headers },
        body: answer.csv,
      });
    } else if ("raw" in answer) {
      await route.fulfill({ status: answer.status, contentType: answer.contentType, body: answer.raw });
    } else if ("abort" in answer) {
      await route.abort("failed");
    } else {
      await route.fulfill({ status: answer.status, contentType: "application/json", body: JSON.stringify({ error: answer.error }) });
    }
  });
  return seen;
}

const panel = (page: Page) => page.locator("#pairingPanel");
const checkButton = (page: Page) => page.locator("#pairingButton");
const downloadButton = (page: Page) => page.locator("#pairingDownload");
const result = (page: Page) => page.locator("#pairingResult");
const message = (page: Page) => page.locator("#pairingMessage");
const downloadMessage = (page: Page) => page.locator("#pairingDownloadMessage");
const tab = (page: Page, id: string) => page.locator(`#projectTabs .project-tab[data-project="${id}"]`);

async function check(page: Page, from = "", to = "") {
  await page.locator("#pairingFrom").fill(from);
  await page.locator("#pairingTo").fill(to);
  await checkButton(page).click();
}

function countDownloads(page: Page) {
  const downloads: import("@playwright/test").Download[] = [];
  page.on("download", (download) => downloads.push(download));
  return downloads;
}

function manyExceptions(count: number): Exception[] {
  return Array.from({ length: count }, (_, i) => ({ from: 1000 + i * 2, to: 1000 + i * 2, status: "missing" }));
}

function csvBody(rows: string[]): Buffer {
  return Buffer.concat([Buffer.from([0xef, 0xbb, 0xbf]), Buffer.from(rows.join("\n") + "\n", "utf8")]);
}

const CSV = csvBody([
  "流水號,L 時間,L 來源,R 時間,R 來源,狀態,改配的新號",
  "0,2026-12-04T02:15:30Z,本工站配號,2026-12-04T02:16:01Z,本工站配號,成對,",
  "1,,,,,缺號,",
  "2,,,,,作廢，沒有改配的新號,",
  "3,2026-12-04T02:20:00Z,晶片上已有,,,只有 L,",
]);

// Screenshots for the pull request are taken only when SERIAL_PAIRING_SHOTS
// names a directory outside the repository.
async function shot(page: Page, name: string) {
  const dir = process.env.SERIAL_PAIRING_SHOTS;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  await panel(page).screenshot({ path: path.join(dir, name) });
}

test.describe("serial pairing", () => {
  test("absent for a project without serials and for one with a problem", async ({ page }) => {
    const seen = await routePairing(page, []);
    await gotoApp(page, {
      projects: [
        serialProject("proj-a", "專案甲"),
        serialProject("proj-b", "專案乙", { ready: false, limit: 99999, problem: "配號紀錄檔內容無效，請聯絡工程人員" }),
        serialProject("proj-c", "專案丙", READY()),
      ],
    });

    await tab(page, "proj-a").click();
    await expect(panel(page)).toBeHidden();
    await tab(page, "proj-b").click();
    await expect(page.locator("#serialBlocked")).toBeVisible();
    await expect(panel(page)).toBeHidden();
    await tab(page, "proj-c").click();
    await expect(panel(page)).toBeVisible();
    expect(seen).toHaveLength(0);
  });

  test("default range: the request has no range and every part of the reply is shown", async ({ page }) => {
    const seen = await routePairing(page, [{ json: report({ default: { from: 100, to: 133, top: 133, truncated: false } }) }]);
    await gotoApp(page, oneProject(READY()));

    await expect(downloadButton(page)).toBeDisabled();
    await check(page);

    await expect(result(page)).toBeVisible();
    expect(seen).toHaveLength(1);
    expect(seen[0].url.searchParams.get("project")).toBe("proj-a");
    expect(seen[0].url.searchParams.has("from")).toBe(false);
    expect(seen[0].url.searchParams.has("to")).toBe(false);
    expect(seen[0].url.searchParams.has("format")).toBe(false);
    expect(seen[0].token).toBe("playwright");

    await expect(page.locator("#pairingRange")).toHaveText(rangeLine(100, 133));
    await expect(page.locator("#pairingDefault")).toHaveText("沒有填範圍，使用預設範圍：起始流水號 100 到本工站配出的最大號 133");
    await expect(page.locator("#pairingPaired")).toHaveText("18");
    await expect(page.locator("#pairingOnlyL")).toHaveText("2");
    await expect(page.locator("#pairingOnlyR")).toHaveText("1");
    await expect(page.locator("#pairingMissing")).toHaveText("10");
    await expect(page.locator("#pairingVoid")).toHaveText("2");
    await expect(page.locator("#pairingUnfinished")).toHaveText("1");
    await expect(page.locator("#pairingSummary dt")).toHaveText(["成對", "只有 L", "只有 R", "缺號", "作廢", "未完成"]);
    await expect(page.locator("#pairingExceptionsTitle")).toHaveText("例外：共 11 項");
    await expect(page.locator("#pairingExceptions li")).toHaveText([
      "104 · 作廢 · 改配的新號：131、140",
      "105 · 作廢 · 沒有改配的新號",
      "110 · 只有 L · R 未完成",
      "111 · 只有 R",
      "112 · 成對 · L、R 來源為晶片上已有",
      "113 · 只有 L · L 來源為晶片上已有",
      "114 · 只有 R · L 未完成",
      "115 · 成對 · R 來源為晶片上已有",
      "116 · 作廢 · 改配的新號：141 · L 來源為晶片上已有",
      "120 到 129 · 缺號",
      "130 · 未完成",
    ]);
    await expect(page.locator("#pairingNotes li")).toHaveText(NOTES);
    await expect(page.locator("#pairingExceptionsNote")).toBeHidden();
    await expect(page.locator(".pairing-download")).toContainText("CSV 依下載當下的配號紀錄產生");
    await expect(message(page)).toBeHidden();
    await expect(downloadButton(page)).toBeEnabled();
    await shot(page, "1-result.png");
  });

  test("a range without exceptions says so", async ({ page }) => {
    await routePairing(page, [{ json: report({ from: 100, to: 103, summary: { ...SUMMARY, paired: 4 }, exceptions: [] }) }]);
    await gotoApp(page, oneProject(READY()));
    await check(page, "100", "103");

    await expect(page.locator("#pairingExceptionsTitle")).toHaveText("例外：沒有");
    await expect(page.locator("#pairingExceptions")).toBeHidden();
    await expect(page.locator("#pairingDefault")).toBeHidden();
  });

  test("a truncated default range names where the check stopped and the top serial", async ({ page }) => {
    await routePairing(page, [{ json: report({ from: 5, to: 1000004, default: { from: 5, to: 1000004, top: 2500000, truncated: true } }) }]);
    await gotoApp(page, oneProject(READY()));
    await check(page);

    const note = page.locator("#pairingDefault");
    await expect(note).toHaveText(
      "沒有填範圍，使用預設範圍：起始流水號 5 到本工站配出的最大號 2500000。一次最多核對一百萬個號，這次只核對 5 到 1000004；1000005 之後的號請在起、迄自行填入分段核對。",
    );
    await expect(note).toHaveClass("serial-notice");
    await expect(page.locator("#pairingRange")).toHaveText(rangeLine(5, 1000004));
  });

  test("a given range is sent without leading zeros, and 0 is sent as 0", async ({ page }) => {
    const seen = await routePairing(page, [{ json: report({ from: 7, to: 12 }) }, { json: report({ from: 0, to: 5 }) }]);
    await gotoApp(page, oneProject(READY()));

    await check(page, " 007 ", "0012");
    await expect(page.locator("#pairingRange")).toHaveText(rangeLine(7, 12));
    expect(seen[0].url.searchParams.get("project")).toBe("proj-a");
    expect(seen[0].url.searchParams.get("from")).toBe("7");
    expect(seen[0].url.searchParams.get("to")).toBe("12");

    await check(page, "000", "5");
    await expect(page.locator("#pairingRange")).toHaveText(rangeLine(0, 5));
    expect(seen[1].url.searchParams.get("from")).toBe("0");
    expect(seen[1].url.searchParams.get("to")).toBe("5");
  });

  test("only one end filled is not sent", async ({ page }) => {
    const seen = await routePairing(page, []);
    await gotoApp(page, oneProject(READY()));

    await check(page, "100", "");
    await expect(message(page)).toHaveText("起與迄要同時填，或同時留空以核對預設範圍");
    await expect(message(page)).toHaveClass("serial-error");
    await check(page, "", "200");
    await expect(message(page)).toHaveText("起與迄要同時填，或同時留空以核對預設範圍");
    expect(seen).toHaveLength(0);
    await expect(result(page)).toBeHidden();
  });

  test("a value that is not a non-negative decimal integer is not sent", async ({ page }) => {
    const seen = await routePairing(page, []);
    await gotoApp(page, oneProject(READY()));

    for (const [from, to] of [["abc", "10"], ["1", "-2"], ["1.5", "3"], ["0x10", "20"], ["１", "2"]]) {
      await check(page, from, to);
      await expect(message(page)).toHaveText("起、迄只能填 0 以上的整數，請重新輸入");
    }
    expect(seen).toHaveLength(0);
  });

  for (const [reason, text] of [
    ["startUnset", "尚未設定起始流水號，沒有預設範圍；請輸入要核對的範圍"],
    ["nothingHandedOut", "起始流水號以上還沒有本工站配出的流水號，沒有預設範圍；請輸入要核對的範圍"],
  ]) {
    test(`noDefault ${reason}: the message is shown without a summary`, async ({ page }) => {
      await routePairing(page, [{ json: report() }, { json: { noDefault: { reason, message: text } } }]);
      await gotoApp(page, oneProject(READY()));

      await check(page, "100", "133");
      await expect(result(page)).toBeVisible();
      await check(page);
      await expect(message(page)).toHaveText(text);
      await expect(message(page)).toHaveClass("serial-notice");
      await expect(result(page)).toBeHidden();
      await expect(page.locator("#pairingSummary")).toBeHidden();
      await expect(downloadButton(page)).toBeDisabled();
      if (reason === "startUnset") await shot(page, "3-no-default.png");
    });
  }

  test("more than 200 exceptions: only the first 200 are listed and the total is named", async ({ page }) => {
    await routePairing(page, [{ json: report({ from: 1000, to: 1600, exceptions: manyExceptions(250) }) }]);
    await gotoApp(page, oneProject(READY()));
    await check(page, "1000", "1600");

    await expect(page.locator("#pairingExceptions li")).toHaveCount(200);
    await expect(page.locator("#pairingExceptions li").first()).toHaveText("1000 · 缺號");
    await expect(page.locator("#pairingExceptions li").last()).toHaveText("1398 · 缺號");
    await expect(page.locator("#pairingExceptionsTitle")).toHaveText("例外：共 250 項");
    await expect(page.locator("#pairingExceptionsNote")).toHaveText("例外共 250 項，這裡只列出前 200 項；完整清單請下載 CSV。");
    const box = await page.locator("#pairingExceptions").boundingBox();
    expect(box!.height).toBeLessThan(400);
  });

  test("exceptions cut by the server: the returned count, the total and the CSV are named", async ({ page }) => {
    await routePairing(page, [
      {
        json: report({
          from: 1000,
          to: 30000,
          exceptions: manyExceptions(10000),
          exceptionsTruncated: true,
          exceptionsTotal: 12345,
        }),
      },
    ]);
    await gotoApp(page, oneProject(READY()));
    await check(page, "1000", "30000");

    await expect(page.locator("#pairingExceptionsTitle")).toHaveText("例外：共 12345 項");
    await expect(page.locator("#pairingExceptionsNote")).toHaveText(
      "例外共 12345 項，這裡只列出前 200 項；完整清單請下載 CSV。上方六個數字是整個核對範圍的完整結果。",
    );
    await expect(page.locator("#pairingExceptions li")).toHaveCount(200);
    await expect(page.locator("#pairingPaired")).toHaveText("18");
    await shot(page, "2-exceptions-cut.png");
  });

  test("notes from the server are shown as plain text, one per line", async ({ page }) => {
    const notes = ["第一則 <b>不是標記</b>", "第二則"];
    await routePairing(page, [{ json: report({ notes }) }]);
    await gotoApp(page, oneProject(READY()));
    await check(page);

    await expect(page.locator("#pairingNotes li")).toHaveText(notes);
    await expect(page.locator("#pairingNotes b")).toHaveCount(0);
  });

  for (const [status, error] of [
    [400, "範圍的起大於迄"],
    [409, "配號紀錄沒有開啟，無法成對核對"],
  ] as const) {
    test(`${status}: the server message is shown and the previous result is cleared`, async ({ page }) => {
      await routePairing(page, [{ json: report() }, { status, error }]);
      await gotoApp(page, oneProject(READY()));

      await check(page);
      await expect(result(page)).toBeVisible();
      await check(page, "200", "100");

      await expect(message(page)).toHaveText(`成對核對失敗：${error}`);
      await expect(message(page)).toHaveClass("serial-error");
      await expect(message(page)).toHaveAttribute("role", "alert");
      await expect(result(page)).toBeHidden();
      await expect(downloadButton(page)).toBeDisabled();
      await expect(checkButton(page)).toBeEnabled();
    });
  }

  test("switching project clears the result and the inputs", async ({ page }) => {
    await routePairing(page, [{ json: report() }]);
    await gotoApp(page, twoProjects());
    await tab(page, "proj-a").click();

    await check(page, "100", "133");
    await expect(result(page)).toBeVisible();
    await tab(page, "proj-b").click();

    await expect(result(page)).toBeHidden();
    await expect(page.locator("#pairingFrom")).toHaveValue("");
    await expect(page.locator("#pairingTo")).toHaveValue("");
    await expect(downloadButton(page)).toBeDisabled();
    await tab(page, "proj-a").click();
    await expect(result(page)).toBeHidden();
  });

  test("a reply that arrives after a project switch is dropped", async ({ page }) => {
    const gate = makeGate();
    const seen = await routePairing(page, [{ json: report(), gate: gate.opened }]);
    await gotoApp(page, twoProjects());
    await tab(page, "proj-a").click();

    await check(page);
    await expect(message(page)).toHaveText("核對中…");
    await expect(checkButton(page)).toBeDisabled();
    await tab(page, "proj-b").click();
    await expect(checkButton(page)).toBeEnabled();
    await expect(message(page)).toBeHidden();
    const answered = page.waitForResponse((response) => isPairing(new URL(response.url())));
    gate.open();
    await answered;

    await page.waitForTimeout(200);
    await expect(result(page)).toBeHidden();
    await expect(message(page)).toBeHidden();
    expect(seen).toHaveLength(1);
  });

  test("two queries answered in reverse order: only the later one is shown", async ({ page }) => {
    const gate = makeGate();
    await routePairing(page, [
      { json: report({ from: 100, to: 133 }), gate: gate.opened },
      { json: report({ from: 200, to: 233 }) },
    ]);
    await gotoApp(page, twoProjects());
    await tab(page, "proj-a").click();

    await check(page, "100", "133");
    await tab(page, "proj-b").click();
    await tab(page, "proj-a").click();
    await check(page, "200", "233");
    await expect(page.locator("#pairingRange")).toHaveText(rangeLine(200, 233));

    const answered = page.waitForResponse((response) => new URL(response.url()).searchParams.get("from") === "100");
    gate.open();
    await answered;
    await page.waitForTimeout(200);
    await expect(page.locator("#pairingRange")).toHaveText(rangeLine(200, 233));
    await expect(checkButton(page)).toBeEnabled();
  });

  test("while a flash is running the check still works and nothing else is locked by it", async ({ page }) => {
    const gate = makeGate();
    await routePairing(page, [{ json: report(), gate: gate.opened }]);
    await gotoApp(page, { ...oneProject(READY()), busy: true });

    await expect(page.locator("#flashButton")).toHaveText("工作進行中");
    await expect(checkButton(page)).toBeEnabled();
    await check(page);
    await expect(checkButton(page)).toBeDisabled();
    await expect(page.locator("#resetButton")).toBeDisabled();
    gate.open();

    await expect(result(page)).toBeVisible();
    await expect(checkButton(page)).toBeEnabled();
    await expect(downloadButton(page)).toBeEnabled();
  });

  test("a check does not lock the other buttons", async ({ page }) => {
    const gate = makeGate();
    await routePairing(page, [{ json: report(), gate: gate.opened }]);
    await gotoApp(page, oneProject(READY()));

    await check(page);
    await expect(checkButton(page)).toBeDisabled();
    await expect(page.locator("#resetButton")).toBeEnabled();
    await expect(page.locator("#detectButton")).toBeEnabled();
    await expect(page.locator("#serialStartButton")).toBeEnabled();
    gate.open();
    await expect(result(page)).toBeVisible();
  });

  test("offline: both buttons are disabled", async ({ page }) => {
    await routePairing(page, [{ json: report() }]);
    await gotoApp(page, oneProject(READY()));
    await check(page);
    await expect(downloadButton(page)).toBeEnabled();

    await page.unroute(STATE_ROUTE);
    await page.route(STATE_ROUTE, (route) => route.abort("failed"));
    await expect(checkButton(page)).toBeDisabled({ timeout: 8000 });
    await expect(downloadButton(page)).toBeDisabled();
  });

  test("download: the CSV of the shown range is saved with the server's file name and the exact bytes", async ({ page }) => {
    const seen = await routePairing(page, [
      { json: report({ from: 0, to: 3, default: { from: 0, to: 3, top: 3, truncated: false } }) },
      {
        csv: CSV,
        headers: { "content-length": String(CSV.length), "content-disposition": 'attachment; filename="pairing-proj-a-0-3.csv"' },
      },
    ]);
    await gotoApp(page, oneProject(READY()));
    await check(page);
    await expect(downloadButton(page)).toBeEnabled();
    await page.locator("#pairingFrom").fill("50");
    await page.locator("#pairingTo").fill("60");

    const downloaded = page.waitForEvent("download");
    await downloadButton(page).click();
    const download = await downloaded;

    expect(seen).toHaveLength(2);
    expect(seen[1].token).toBe("playwright");
    expect(seen[1].url.searchParams.get("project")).toBe("proj-a");
    expect(seen[1].url.searchParams.get("from")).toBe("0");
    expect(seen[1].url.searchParams.get("to")).toBe("3");
    expect(seen[1].url.searchParams.get("format")).toBe("csv");
    expect(download.suggestedFilename()).toBe("pairing-proj-a-0-3.csv");
    expect(fs.readFileSync(await download.path()).equals(CSV)).toBe(true);
    await expect(downloadMessage(page)).toHaveText("已交給瀏覽器存檔：pairing-proj-a-0-3.csv");
    await expect(downloadButton(page)).toBeEnabled();
  });

  test("download without a file name from the server uses the same naming rule", async ({ page }) => {
    await routePairing(page, [
      { json: report({ from: 7, to: 9 }) },
      { csv: CSV, headers: { "content-length": String(CSV.length) } },
    ]);
    await gotoApp(page, oneProject(READY(), "proj.𝟘 b"));
    await check(page, "7", "9");

    const downloaded = page.waitForEvent("download");
    await downloadButton(page).click();
    const download = await downloaded;
    expect(download.suggestedFilename()).toBe("pairing-proj.__b-7-9.csv");
    await expect(downloadMessage(page)).toHaveText("已交給瀏覽器存檔：pairing-proj.__b-7-9.csv");
  });

  test("download: a file name from the server is shown and saved with the same character rule", async ({ page }) => {
    await routePairing(page, [
      { json: report({ from: 7, to: 9 }) },
      {
        csv: CSV,
        headers: { "content-length": String(CSV.length), "content-disposition": 'attachment; filename="pairing-a b<c>-7-9.csv"' },
      },
    ]);
    await gotoApp(page, oneProject(READY()));
    await check(page, "7", "9");

    const downloaded = page.waitForEvent("download");
    await downloadButton(page).click();
    const download = await downloaded;
    expect(download.suggestedFilename()).toBe("pairing-a_b_c_-7-9.csv");
    await expect(downloadMessage(page)).toHaveText("已交給瀏覽器存檔：pairing-a_b_c_-7-9.csv");
  });

  test("download: a length that differs from Content-Length is not saved", async ({ page }) => {
    await routePairing(page, [
      { json: report() },
      { csv: CSV, headers: { "content-length": String(CSV.length + 5) } },
    ]);
    await gotoApp(page, oneProject(READY()));
    const downloads = countDownloads(page);
    await check(page);
    await downloadButton(page).click();

    await expect(downloadMessage(page)).toHaveText("CSV 下載沒有完成：收到的長度與伺服器標示的不符；沒有存檔，請重新下載");
    await expect(downloadMessage(page)).toHaveClass("serial-error");
    await page.waitForTimeout(300);
    expect(downloads).toHaveLength(0);
    await expect(downloadButton(page)).toBeEnabled();
  });

  for (const [name, answer, text] of [
    ["409", { status: 409, error: "配號紀錄沒有開啟，無法成對核對" }, "CSV 下載失敗：配號紀錄沒有開啟，無法成對核對；沒有存檔"],
    ["500 without a JSON body", { raw: "Internal Server Error", status: 500, contentType: "text/plain" }, "CSV 下載失敗：HTTP 500；沒有存檔"],
  ] as const) {
    test(`download: ${name} is not saved and the message is shown`, async ({ page }) => {
      await routePairing(page, [{ json: report() }, answer]);
      await gotoApp(page, oneProject(READY()));
      const downloads = countDownloads(page);
      await check(page);
      await downloadButton(page).click();

      await expect(downloadMessage(page)).toHaveText(text);
      await expect(downloadMessage(page)).toHaveAttribute("role", "alert");
      await page.waitForTimeout(300);
      expect(downloads).toHaveLength(0);
      await expect(result(page)).toBeVisible();
    });
  }

  test("download: the button is disabled while the download runs", async ({ page }) => {
    const gate = makeGate();
    await routePairing(page, [
      { json: report() },
      { csv: CSV, headers: { "content-length": String(CSV.length) }, gate: gate.opened },
    ]);
    await gotoApp(page, oneProject(READY()));
    await check(page);

    const downloaded = page.waitForEvent("download");
    await downloadButton(page).click();
    await expect(downloadButton(page)).toBeDisabled();
    await expect(checkButton(page)).toBeEnabled();
    gate.open();
    await downloaded;
    await expect(downloadButton(page)).toBeEnabled();
  });

  // Route.fulfill always adds a Content-Length and cannot cut a body halfway,
  // so these two answers come from a page-side fetch returning a stream.
  for (const [mode, text] of [
    ["no-length", "CSV 下載沒有完成：伺服器沒有標示長度；沒有存檔，請重新下載"],
    ["cut", "CSV 下載沒有完成：連線在下載途中中斷；沒有存檔，請重新下載"],
  ] as const) {
    test(`download: a streamed answer (${mode}) is not saved`, async ({ page }) => {
      await page.addInitScript(
        ({ mode, bytes }) => {
          const original = window.fetch.bind(window);
          window.fetch = (input, init) => {
            if (!String(input).includes("format=csv")) return original(input, init);
            const body = new ReadableStream({
              start(controller) {
                controller.enqueue(new Uint8Array(bytes));
                if (mode === "cut") controller.error(new TypeError("network error"));
                else controller.close();
              },
            });
            const headers: Record<string, string> = { "Content-Type": "text/csv; charset=utf-8" };
            if (mode === "cut") headers["Content-Length"] = String(bytes.length * 2);
            return Promise.resolve(new Response(body, { status: 200, headers }));
          };
        },
        { mode, bytes: [...CSV] },
      );
      await routePairing(page, [{ json: report() }]);
      await gotoApp(page, oneProject(READY()));
      const downloads = countDownloads(page);
      await check(page);
      await downloadButton(page).click();

      await expect(downloadMessage(page)).toHaveText(text);
      await expect(downloadMessage(page)).toHaveClass("serial-error");
      await page.waitForTimeout(300);
      expect(downloads).toHaveLength(0);
      await expect(downloadButton(page)).toBeEnabled();
    });
  }

  test("download: a network failure is not saved and says so", async ({ page }) => {
    await routePairing(page, [{ json: report() }, { abort: true }]);
    await gotoApp(page, oneProject(READY()));
    const downloads = countDownloads(page);
    await check(page);
    await downloadButton(page).click();

    await expect(downloadMessage(page)).toHaveText(/^CSV 下載失敗，沒有存檔：連不上本機服務/);
    await page.waitForTimeout(300);
    expect(downloads).toHaveLength(0);
  });

  test("the result and the edited inputs stay through state polls", async ({ page }) => {
    await routePairing(page, [{ json: report() }]);
    await gotoApp(page, oneProject(READY()));
    await check(page, "100", "133");
    await expect(result(page)).toBeVisible();
    await page.locator("#pairingFrom").fill("300");
    await page.locator("#pairingTo").fill("400");

    const polls = page.waitForResponse((response) => response.url().endsWith("/api/state"), { timeout: 8000 });
    await polls;
    await page.waitForResponse((response) => response.url().endsWith("/api/state"), { timeout: 8000 });

    await expect(result(page)).toBeVisible();
    await expect(page.locator("#pairingRange")).toHaveText(rangeLine(100, 133));
    await expect(page.locator("#pairingFrom")).toHaveValue("300");
    await expect(page.locator("#pairingTo")).toHaveValue("400");
    await expect(downloadButton(page)).toBeEnabled();
  });

  for (const [name, answer, text] of [
    ["a network failure", { abort: true }, /^成對核對失敗：連不上本機服務/],
    ["a 200 that is not JSON", { raw: "<html>proxy</html>", status: 200, contentType: "text/html" }, /^成對核對失敗：無法辨識成對核對的回應$/],
    [
      "a shape that cannot be read",
      { json: report({ exceptions: [EXCEPTIONS[0], null] }) },
      /^成對核對失敗：無法辨識成對核對的回應$/,
    ],
  ] as const) {
    test(`${name} clears the result and disables the download`, async ({ page }) => {
      await routePairing(page, [{ json: report() }, answer as Answer]);
      await gotoApp(page, oneProject(READY()));
      await check(page);
      await expect(downloadButton(page)).toBeEnabled();
      await check(page, "100", "133");

      await expect(message(page)).toHaveText(text);
      await expect(message(page)).toHaveClass("serial-error");
      await expect(result(page)).toBeHidden();
      await expect(downloadButton(page)).toBeDisabled();
      await expect(checkButton(page)).toBeEnabled();
    });
  }

  test("Enter in an input sends the check without reloading the page", async ({ page }) => {
    const seen = await routePairing(page, [{ json: report({ from: 100, to: 133 }) }]);
    await gotoApp(page, oneProject(READY()));
    await page.evaluate(() => ((window as unknown as { pairingMarker: boolean }).pairingMarker = true));

    await page.locator("#pairingFrom").fill("100");
    await page.locator("#pairingTo").fill("133");
    await page.locator("#pairingTo").press("Enter");

    await expect(page.locator("#pairingRange")).toHaveText(rangeLine(100, 133));
    expect(seen).toHaveLength(1);
    expect(seen[0].url.searchParams.get("from")).toBe("100");
    expect(await page.evaluate(() => (window as unknown as { pairingMarker?: boolean }).pairingMarker)).toBe(true);
  });
});
