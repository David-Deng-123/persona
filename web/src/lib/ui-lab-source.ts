// A missing field is an older hub. Null advertises support without overriding a browser choice.
import { t } from "../i18n";
import { api, ApiError, credentialOwner } from "./api";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "./configuration/contract";
import { localTaskDetailTabs, subscribeTaskDetailTabs, writeTaskDetailTabs } from "./ui-lab-preferences";
import { TASK_DETAIL_TABS_ID, type UILabId } from "./labs-catalog";
import { MANAGER_HEADER, sameManager, shownManager } from "./manager-choice";
import { getState, onHubEvent, patchAssistant } from "./store";
import type { AssistantInfo } from "./types";

type Profile = Pick<AssistantInfo, "manager" | "settings_revision" | UILabId>;

export function uiLabSource(manager: string, id: UILabId,
  preference: { readLocal(): boolean; writeLocal(on: boolean): boolean; subscribeLocal(changed: () => void): () => void },
  document: (enabled: boolean, revision: string, shared: boolean) => ConfigurationDocument,
): ConfigurationSource {
  const headers = { [MANAGER_HEADER]: manager };
  const value = (profile: Profile) => {
    if (!sameManager(profile.manager, manager)) throw new ConfigurationError("configuration_unavailable");
    return profile[id];
  };
  const form = (raw: boolean | null | undefined) => {
    const enabled = raw ?? preference.readLocal();
    return document(enabled, raw === undefined ? String(enabled) : `hub:${raw}`, raw !== undefined);
  };
  const read = async (signal?: AbortSignal) => form(value(await api<Profile>("/assistant", { headers, signal })));
  return {
    key: `labs:${id}:${manager}`,
    read,
    async update(update, signal) {
      const shared = update.revision.startsWith("hub:");
      const expected = update.revision === "hub:null" ? null : update.revision === "hub:true";
      const refused = checkUpdate(form(shared ? expected : undefined), update);
      if (refused) throw refused;
      const next = !update.reset?.includes(id) && update.changes?.[id] === true;
      const owner = credentialOwner();
      if (!shared) {
        // An upgrade while Settings is open must not silently redirect a shared write to storage.
        if ((await read(signal)).revision !== update.revision || owner !== credentialOwner()) throw new ConfigurationError("configuration_conflict");
        if (!preference.writeLocal(next)) throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
        return form(undefined);
      }
      try {
        const profile = await api<Profile>("/assistant", {
          method: "PUT", headers, signal, json: { [id]: next, expected_ui_labs: { [id]: expected } },
        });
        if (value(profile) !== next) throw new ConfigurationError("configuration_unavailable");
        if (!signal?.aborted && owner === credentialOwner() && sameManager(manager, shownManager()) && sameManager(getState().assistant?.manager, manager)) {
          patchAssistant({ [id]: next, ...(profile.settings_revision && { settings_revision: profile.settings_revision }) });
        }
        return form(next);
      } catch (error) {
        if (error instanceof ApiError) throw ConfigurationError.fromBody(error.body, error.status);
        throw error;
      }
    },
    subscribe(changed) {
      const stopLocal = preference.subscribeLocal(changed);
      const stopHub = onHubEvent("assistant_settings", (event) => {
        if (event.manager === manager) changed();
      });
      return () => { stopLocal(); stopHub(); };
    },
  };
}

export function taskDetailTabsLabsSource(manager: string) {
  const id = TASK_DETAIL_TABS_ID;
  return uiLabSource(manager, id, {
    readLocal: localTaskDetailTabs, writeLocal: writeTaskDetailTabs, subscribeLocal: subscribeTaskDetailTabs,
  }, (enabled, revision, shared) => ({
    schema_version: CONFIGURATION_VERSION, id, revision, title: t("tasks-core.title"),
    groups: [{ id, title: t("settings-labs.trial"), fields: [{
      id, kind: "toggle", default: false,
      title: t("settings-labs.task_tabs_title"), description: t("settings-labs.task_tabs_hint"),
      details: [
        { title: t("settings-labs.scope"), description: t(shared ? "settings-labs.task_tabs_scope" : "settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.task_tabs_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.task_tabs_rollback") },
      ],
    }] }],
    values: { [id]: enabled },
  }));
}
