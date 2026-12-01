import { test, expect, Page } from "@playwright/test";
import {
  gotoApp,
  defaultState,
  ndjson,
  firmwareFile,
  makeGate,
  projectState,
  AppState,
  FLASH_ROUTE,
  RESET_ROUTE,
  STATE_ROUTE,
} from "./helpers";

// Project tabs: the optional `projects` / `projectWarnings` fields of
// /api/state. Mirrors renderProjects(), selectProject() and the project field
// added to /api/flash and /api/reset in cmd/nrf-factory/web/index.html.

const TWO_PROJECTS = (): Partial<AppState> => ({
  leftCount: 7,
  rightCount: 5,
  projects: [projectState("proj-a", "專案甲", 3, 2), projectState("proj-b", "專案乙", 4, 3)],
});

const tabs = (page: Page) => page.locator("#projectTabs .project-tab");
const tab = (page: Page, id: string) => page.locator(`#projectTabs .project-tab[data-project="${id}"]`);

// Multipart field value from a captured request body.
function formField(body: string | null, name: string): string | null {
  const match = new RegExp(`name="${name}"\\r\\n\\r\\n([^\\r]*)\\r\\n`).exec(body || "");
  return match ? match[1] : null;
}

test.describe("project tabs", () => {
  test("no projects field: tab bar hidden and top-level counts shown", async ({ page }) => {
    await gotoApp(page, { leftCount: 4, rightCount: 2 });

    await expect(page.locator("#projectTabs")).toBeHidden();
    await expect(tabs(page)).toHaveCount(0);
    await expect(page.locator("#leftCount")).toHaveText("4");
    await expect(page.locator("#rightCount")).toHaveText("2");
  });

  test("a single project keeps the tab bar hidden", async ({ page }) => {
    await gotoApp(page, {
      leftCount: 1,
      rightCount: 1,
      projects: [projectState("", "", 1, 1)],
    });

    await expect(page.locator("#projectTabs")).toBeHidden();
    await expect(page.locator("#leftCount")).toHaveText("1");
    await expect(page.locator("#rightCount")).toHaveText("1");
  });

  test("two projects: two tabs, first selected, first project's counts", async ({ page }) => {
    await gotoApp(page, TWO_PROJECTS());

    await expect(page.locator("#projectTabs")).toBeVisible();
    await expect(page.locator("#projectTabs")).toHaveAttribute("role", "group");
    await expect(page.locator("#projectTabs")).toHaveAttribute("aria-label", "選擇專案");
    await expect(tabs(page)).toHaveCount(2);
    for (const button of await tabs(page).all()) {
      await expect(button).not.toHaveAttribute("role", /.*/);
      await expect(button).not.toHaveAttribute("aria-selected", /.*/);
    }
    await expect(tabs(page)).toHaveText(["專案甲", "專案乙"]);
    await expect(tab(page, "proj-a")).toHaveAttribute("aria-pressed", "true");
    await expect(tab(page, "proj-a")).toHaveClass(/active/);
    await expect(tab(page, "proj-b")).toHaveAttribute("aria-pressed", "false");
    await expect(page.locator("#leftCount")).toHaveText("3");
    await expect(page.locator("#rightCount")).toHaveText("2");
  });

  test("switching tabs shows the second project's counts and clears firmware", async ({ page }) => {
    await gotoApp(page, TWO_PROJECTS());
    await page.setInputFiles("#firmware", firmwareFile("first.hex"));
    await expect(page.locator("#flashButton")).toBeEnabled();
    await expect(page.locator("#fileName")).toHaveText("first.hex");

    await tab(page, "proj-b").click();

    await expect(tab(page, "proj-b")).toHaveAttribute("aria-pressed", "true");
    await expect(tab(page, "proj-a")).toHaveAttribute("aria-pressed", "false");
    await expect(page.locator("#leftCount")).toHaveText("4");
    await expect(page.locator("#rightCount")).toHaveText("3");
    await expect(page.locator("#fileName")).toHaveText("選擇 .hex 韌體");
    await expect(page.locator("#fileHint")).toHaveText("檔案不會嵌入程式");
    expect(await page.locator("#firmware").evaluate((el: HTMLInputElement) => el.files!.length)).toBe(0);
    await expect(page.locator("#flashButton")).toBeDisabled();
    await expect(page.locator(".log-line", { hasText: "切換到專案 專案乙" })).toHaveCount(1);
  });

  test("flash and reset requests carry the selected project", async ({ page }) => {
    await gotoApp(page, TWO_PROJECTS());
    await tab(page, "proj-b").click();
    await page.setInputFiles("#firmware", firmwareFile());

    let flashBody: string | null = null;
    await page.route(FLASH_ROUTE, async (route) => {
      flashBody = route.request().postData();
      await route.fulfill({
        status: 200,
        contentType: "application/x-ndjson; charset=utf-8",
        body: ndjson([
          {
            level: "success",
            message: "L 側燒錄成功",
            done: true,
            success: true,
            state: defaultState({
              leftCount: 8,
              rightCount: 5,
              projects: [projectState("proj-a", "專案甲", 3, 2), projectState("proj-b", "專案乙", 5, 3)],
            }),
          },
        ]),
      });
    });

    await page.locator("#flashButton").click();
    await expect(page.locator(".log-line", { hasText: "L 側燒錄成功" })).toHaveCount(1);
    expect(formField(flashBody, "project")).toBe("proj-b");
    expect(formField(flashBody, "side")).toBe("L");
    await expect(page.locator("#leftCount")).toHaveText("5");

    let resetBody: string | null = null;
    await page.route(RESET_ROUTE, async (route) => {
      resetBody = route.request().postData();
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(
          defaultState({
            leftCount: 3,
            rightCount: 2,
            projects: [projectState("proj-a", "專案甲", 3, 2), projectState("proj-b", "專案乙", 0, 0)],
          }),
        ),
      });
    });

    await page.locator("#resetButton").click();
    await expect(page.locator("#terminal")).toContainText("L/R 成功計數已清除");
    expect(formField(resetBody, "project")).toBe("proj-b");
    await expect(page.locator("#leftCount")).toHaveText("0");
    await expect(page.locator("#rightCount")).toHaveText("0");
  });

  test("project tabs are disabled while a flash is in flight", async ({ page }) => {
    await gotoApp(page, TWO_PROJECTS());
    await page.setInputFiles("#firmware", firmwareFile());

    const gate = makeGate();
    await page.route(FLASH_ROUTE, async (route) => {
      await gate.opened;
      await route.fulfill({
        status: 200,
        contentType: "application/x-ndjson; charset=utf-8",
        body: ndjson([
          { level: "success", message: "L 側燒錄成功", done: true, success: true, state: defaultState(TWO_PROJECTS()) },
        ]),
      });
    });

    await page.locator("#flashButton").click();
    await expect(page.locator("body")).toHaveClass(/busy/);
    await expect(tab(page, "proj-a")).toBeDisabled();
    await expect(tab(page, "proj-b")).toBeDisabled();

    gate.open();
    await expect(page.locator("body")).not.toHaveClass(/busy/);
    await expect(tab(page, "proj-a")).toBeEnabled();
    await expect(tab(page, "proj-b")).toBeEnabled();
  });

  test("projectWarnings are logged once as errors", async ({ page }) => {
    const warnings = ["專案設定檔第 3 行格式錯誤", "專案 proj-x 缺少名稱"];
    await gotoApp(page, { ...TWO_PROJECTS(), projectWarnings: warnings });

    for (const warning of warnings) {
      await expect(page.locator(".log-line", { hasText: warning })).toHaveCount(1);
      await expect(page.locator(".log-line", { hasText: warning })).toHaveClass(/error/);
    }

    // A second render with the same warnings must not log them again.
    await page.route(RESET_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(defaultState({ ...TWO_PROJECTS(), projectWarnings: warnings })),
      }),
    );
    await page.locator("#resetButton").click();
    await expect(page.locator("#terminal")).toContainText("L/R 成功計數已清除");

    for (const warning of warnings) {
      await expect(page.locator(".log-line", { hasText: warning })).toHaveCount(1);
    }
  });

  test("the selected project survives a page reload", async ({ page }) => {
    const state = await gotoApp(page, TWO_PROJECTS());
    await tab(page, "proj-b").click();
    await expect(tab(page, "proj-b")).toHaveAttribute("aria-pressed", "true");

    await page.reload();
    await page.getByText(state.toolMessage, { exact: false }).first().waitFor();

    await expect(tab(page, "proj-b")).toHaveAttribute("aria-pressed", "true");
    await expect(tab(page, "proj-a")).toHaveAttribute("aria-pressed", "false");
    await expect(page.locator("#leftCount")).toHaveText("4");
    await expect(page.locator("#rightCount")).toHaveText("3");
  });

  test("project tabs are disabled when the backend goes offline", async ({ page }) => {
    await gotoApp(page, TWO_PROJECTS());
    await expect(tab(page, "proj-a")).toBeEnabled();

    await page.unroute(STATE_ROUTE);
    await page.route(STATE_ROUTE, (route) => route.abort("failed"));

    // The 3s poll notices the dead backend and markOffline() re-applies state.
    await expect(page.locator("#toolMessage")).toContainText("本機服務已停止", { timeout: 10_000 });
    await expect(tab(page, "proj-a")).toBeDisabled();
    await expect(tab(page, "proj-b")).toBeDisabled();
  });

  test("tabs still render and switch when localStorage throws", async ({ page }) => {
    await page.addInitScript(() => {
      Storage.prototype.getItem = () => {
        throw new Error("storage blocked");
      };
      Storage.prototype.setItem = () => {
        throw new Error("storage blocked");
      };
    });
    await gotoApp(page, TWO_PROJECTS());

    await expect(tabs(page)).toHaveCount(2);
    await expect(tab(page, "proj-a")).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#leftCount")).toHaveText("3");

    await tab(page, "proj-b").click();

    await expect(tab(page, "proj-b")).toHaveAttribute("aria-pressed", "true");
    await expect(tab(page, "proj-a")).toHaveAttribute("aria-pressed", "false");
    await expect(page.locator("#leftCount")).toHaveText("4");
    await expect(page.locator("#rightCount")).toHaveText("3");
  });

  test("selected project vanishing from a polled list clears firmware and logs the switch", async ({ page }) => {
    const state = await gotoApp(page, TWO_PROJECTS());
    await page.setInputFiles("#firmware", firmwareFile("first.hex"));
    await expect(page.locator("#flashButton")).toBeEnabled();

    // proj-a (selected) disappears on the next poll.
    state.projects = [projectState("proj-b", "專案乙", 4, 3), projectState("proj-c", "專案丙", 1, 0)];

    await expect(page.locator(".log-line", { hasText: "專案清單已變更，切換到專案 專案乙" })).toHaveCount(1, {
      timeout: 10_000,
    });
    await expect(tab(page, "proj-b")).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#fileName")).toHaveText("選擇 .hex 韌體");
    await expect(page.locator("#fileHint")).toHaveText("檔案不會嵌入程式");
    expect(await page.locator("#firmware").evaluate((el: HTMLInputElement) => el.files!.length)).toBe(0);
    await expect(page.locator("#flashButton")).toBeDisabled();
    await expect(page.locator("#leftCount")).toHaveText("4");
    await expect(page.locator("#rightCount")).toHaveText("3");
  });

  test("a single named project hides the tab bar but flashes with its project id", async ({ page }) => {
    await gotoApp(page, { leftCount: 2, rightCount: 1, projects: [projectState("proj-a", "專案甲", 2, 1)] });
    await expect(page.locator("#projectTabs")).toBeHidden();
    await page.setInputFiles("#firmware", firmwareFile());

    let flashBody: string | null = null;
    await page.route(FLASH_ROUTE, async (route) => {
      flashBody = route.request().postData();
      await route.fulfill({
        status: 200,
        contentType: "application/x-ndjson; charset=utf-8",
        body: ndjson([
          {
            level: "success",
            message: "L 側燒錄成功",
            done: true,
            success: true,
            state: defaultState({ leftCount: 3, rightCount: 1, projects: [projectState("proj-a", "專案甲", 3, 1)] }),
          },
        ]),
      });
    });

    await page.locator("#flashButton").click();
    await expect(page.locator(".log-line", { hasText: "L 側燒錄成功" })).toHaveCount(1);
    expect(formField(flashBody, "project")).toBe("proj-a");
  });

  test("default project: flash has no project field and reset has no body", async ({ page }) => {
    await gotoApp(page, { leftCount: 1, rightCount: 1, projects: [projectState("", "", 1, 1)] });
    await page.setInputFiles("#firmware", firmwareFile());

    let flashBody: string | null = null;
    await page.route(FLASH_ROUTE, async (route) => {
      flashBody = route.request().postData();
      await route.fulfill({
        status: 200,
        contentType: "application/x-ndjson; charset=utf-8",
        body: ndjson([
          {
            level: "success",
            message: "L 側燒錄成功",
            done: true,
            success: true,
            state: defaultState({ leftCount: 2, rightCount: 1, projects: [projectState("", "", 2, 1)] }),
          },
        ]),
      });
    });

    await page.locator("#flashButton").click();
    await expect(page.locator(".log-line", { hasText: "L 側燒錄成功" })).toHaveCount(1);
    expect(formField(flashBody, "side")).toBe("L");
    expect(flashBody).not.toContain('name="project"');

    let resetBody: string | null = "unset";
    await page.route(RESET_ROUTE, async (route) => {
      resetBody = route.request().postData();
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(defaultState({ projects: [projectState("", "", 0, 0)] })),
      });
    });

    await page.locator("#resetButton").click();
    await expect(page.locator(".log-line", { hasText: "L/R 成功計數已清除" })).toHaveText("L/R 成功計數已清除");
    expect(resetBody).toBeNull();
  });

  test("reset with two projects names the selected project in the log", async ({ page }) => {
    await gotoApp(page, TWO_PROJECTS());
    await tab(page, "proj-b").click();

    await page.route(RESET_ROUTE, (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(
          defaultState({
            leftCount: 3,
            rightCount: 2,
            projects: [projectState("proj-a", "專案甲", 3, 2), projectState("proj-b", "專案乙", 0, 0)],
          }),
        ),
      }),
    );

    await page.locator("#resetButton").click();
    await expect(page.locator(".log-line", { hasText: "專案乙：L/R 成功計數已清除" })).toHaveCount(1);
  });
});
