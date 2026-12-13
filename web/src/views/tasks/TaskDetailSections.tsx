import { useId, type ReactNode } from "react";
import { t } from "../../i18n";
import { TabPanel, Tabs } from "../../ui/Tabs";

export type DetailTab = "overview" | "progress" | "relations" | "sources";

interface Sections {
  tab?: DetailTab;
  onTab: (tab: DetailTab) => void;
  progressCount: number;
  sourceCount: number;
  header: ReactNode;
  stage: ReactNode;
  progress: ReactNode;
  wait: ReactNode;
  blockers: ReactNode;
  blocks: ReactNode;
  communication: ReactNode;
  sources: ReactNode;
  brief: ReactNode;
  agents: ReactNode;
  deliveries: ReactNode;
  externalRun: ReactNode;
  decisions: ReactNode;
  notes: ReactNode;
  images: ReactNode;
  quickAdd: ReactNode;
  relations: ReactNode;
  history: ReactNode;
  events: ReactNode;
}

// Both layouts use the same controls and drafts. The relations slot supplies the header and
// repository bindings even when another tab is selected, so keep the panels mounted.
export function TaskDetailSections(s: Sections) {
  const idBase = useId();
  if (!s.tab) return (
    <div className="tasks-core-detail-body">
      {s.header}{s.progress}{s.wait}{s.blockers}{s.blocks}{s.communication}
      {s.sources}{s.brief}{s.agents}{s.externalRun}{s.decisions}{s.notes}{s.images}
      {s.quickAdd}{s.relations}{s.history}{s.events}
    </div>
  );
  return (
    <div className="tasks-core-detail-body task-detail-tabs">
      {s.header}
      {s.notes}
      <Tabs<DetailTab> label={t("tasks-core.detail_tabs")} idBase={idBase} value={s.tab} onChange={s.onTab}
        items={[
          { id: "overview", label: t("tasks-core.tab_overview") },
          { id: "progress", label: t("tasks-core.tab_progress"), count: s.progressCount },
          { id: "relations", label: t("tasks-core.tab_relations") },
          { id: "sources", label: t("tasks-core.tab_sources"), count: s.sourceCount },
        ]}
      />
      <TabPanel idBase={idBase} id="overview" hidden={s.tab !== "overview"}>
        <div className="task-detail-columns">
          {s.brief || <p className="text-meta text-ink-3">{t("tasks-core.no_criteria")}</p>}
          {(s.agents || s.deliveries) && <div className="flex min-w-0 flex-col gap-4">{s.agents}{s.deliveries}</div>}
        </div>
        {s.decisions}
        {s.images}
      </TabPanel>
      <TabPanel idBase={idBase} id="progress" hidden={s.tab !== "progress"}>
        {s.stage}
        {s.wait}
        {s.progress}
        {s.events}
        {s.history}
        {!s.stage && !s.wait && !s.events && !s.history && <p className="task-progress-empty text-meta text-ink-3">{t("tasks-core.no_progress")}</p>}
      </TabPanel>
      <TabPanel idBase={idBase} id="relations" hidden={s.tab !== "relations"}>
        {s.blockers}
        {s.blocks}
        {s.relations}
        {s.communication}
      </TabPanel>
      <TabPanel idBase={idBase} id="sources" hidden={s.tab !== "sources"}>
        {s.sources || <p className="text-meta text-ink-3">{t("tasks-core.no_sources")}</p>}
        {s.externalRun}
      </TabPanel>
      {s.quickAdd}
    </div>
  );
}
