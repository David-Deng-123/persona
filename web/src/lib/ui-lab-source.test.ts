// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { api } from "./api";
import { parseDocument } from "./configuration/contract";
import { MANAGER_HEADER } from "./manager-choice";
import { TASK_DETAIL_TABS_KEY } from "./ui-lab-preferences";
import { taskDetailTabsLabsSource } from "./ui-lab-source";

vi.mock("./api", async (original) => ({ ...await original<typeof import("./api")>(), api: vi.fn() }));
const request = vi.mocked(api);
const manager = "example";
const source = taskDetailTabsLabsSource(manager);
const changes = { task_detail_tabs: true };

afterEach(() => {
  request.mockReset();
  localStorage.clear();
});

it("saves and resets the shared trial with the manager and previous nullable value", async () => {
  request.mockResolvedValueOnce({ manager, task_detail_tabs: null });
  const { doc } = parseDocument(await source.read());
  expect(doc.values.task_detail_tabs).toBe(false);
  expect(doc.groups[0].fields[0]).toMatchObject({ kind: "toggle", default: false });
  request.mockResolvedValueOnce({ manager, task_detail_tabs: true });
  const saved = parseDocument(await source.update({ ...doc, changes })).doc;
  expect(saved.values.task_detail_tabs).toBe(true);
  expect(request).toHaveBeenLastCalledWith("/assistant", expect.objectContaining({
    method: "PUT", headers: { [MANAGER_HEADER]: manager },
    json: { task_detail_tabs: true, expected_ui_labs: { task_detail_tabs: null } },
  }));
  request.mockResolvedValueOnce({ manager, task_detail_tabs: false });
  await source.update({ ...saved, reset: ["task_detail_tabs"] });
  expect(request).toHaveBeenLastCalledWith("/assistant", expect.objectContaining({
    json: { task_detail_tabs: false, expected_ui_labs: { task_detail_tabs: true } },
  }));
  expect(localStorage.getItem(TASK_DETAIL_TABS_KEY)).toBeNull();
});

it("uses only local storage on an older hub and refuses a stale form after upgrade", async () => {
  request.mockResolvedValue({ manager });
  const { doc } = parseDocument(await source.read());
  const local = parseDocument(await source.update({ ...doc, changes })).doc;
  expect(localStorage.getItem(TASK_DETAIL_TABS_KEY)).toBe("1");
  expect(request.mock.calls.every(([, options]) => !options?.method)).toBe(true);
  request.mockResolvedValue({ manager, task_detail_tabs: false });
  await expect(source.update({ ...local, reset: ["task_detail_tabs"] })).rejects.toMatchObject({ code: "configuration_conflict" });
  expect(parseDocument(await source.read()).doc.values.task_detail_tabs).toBe(false);
  expect(localStorage.getItem(TASK_DETAIL_TABS_KEY)).toBe("1");
  request.mockResolvedValueOnce({ manager: "other", task_detail_tabs: true });
  await expect(source.read()).rejects.toMatchObject({ code: "configuration_unavailable" });
});
