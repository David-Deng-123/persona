import { storePreference, subscribePreference } from "./labs";
import { TASK_DETAIL_TABS_ID } from "./labs-catalog";

// The legacy browser preference remains available until this assistant saves a shared choice.
export const TASK_DETAIL_TABS_KEY = `persona.labs.${TASK_DETAIL_TABS_ID}`;
const taskTabsListeners = new Set<() => void>();

export function localTaskDetailTabs(): boolean {
  try { return localStorage.getItem(TASK_DETAIL_TABS_KEY) === "1"; }
  catch { return false; }
}

export function subscribeTaskDetailTabs(listener: () => void) {
  return subscribePreference(TASK_DETAIL_TABS_KEY, taskTabsListeners, () => listener());
}

export function writeTaskDetailTabs(on: boolean) {
  return storePreference(TASK_DETAIL_TABS_KEY, on ? "1" : null, taskTabsListeners);
}
