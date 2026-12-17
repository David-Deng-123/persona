import { useLayoutEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, errorText } from "../../lib/api";
import { conversationAPIPath, conversationSwitchState, waitForConversationSwitch } from "../../lib/conversation-switch";
import { uuid } from "../../lib/format";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { useStore } from "../../lib/store";
import type { Session } from "../../lib/types";
import { Button, Dialog, toast } from "../../ui/atoms";

// Mounted for one opening. Pin the epoch the owner is confirming and reuse the operation on a lost response.
export function NewSegmentDialog({ open, session, blocked, onClose }: {
  open: boolean;
  session: Session;
  blocked: boolean;
  onClose: () => void;
}) {
  const { machine_id, session_id, manager } = session;
  const direction = useStore((s) => s.assistant?.leaders?.includes(session_id));
  const [carry, setCarry] = useState<"summary" | "none">("summary");
  const [epoch, setEpoch] = useState<number>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [operation, setOperation] = useState("");
  const controller = useRef<AbortController | null>(null);
  const submitting = useRef(false);

  useLayoutEffect(() => {
    const request = new AbortController();
    controller.current = request;
    const { signal } = request;
    void conversationSwitchState({ machine_id, session_id }, signal, manager).then((state) => {
      if (signal.aborted) return;
      if (!state.enabled || !Number.isSafeInteger(state.epoch) || state.epoch < 1) {
        setError(t("assistant-assistantchat.segment_unavailable"));
      } else if (state.switch) {
        setError(t("assistant-assistantchat.segment_busy"));
      } else {
        setEpoch(state.epoch);
      }
    }).catch((e) => { if (!signal.aborted) setError(errorText(e)); });
    return () => request.abort();
  }, [machine_id, session_id, manager]);

  async function start() {
    const signal = controller.current?.signal;
    if (!signal || signal.aborted || !epoch || submitting.current || blocked) return;
    submitting.current = true;
    setBusy(true);
    setError("");
    const id = operation || uuid();
    setOperation(id);
    try {
      await api(`${conversationAPIPath(session)}/new-segment`, {
        method: "POST", signal, headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
        json: { machine_id, expected_epoch: epoch, operation_id: id, carry },
      });
      await waitForConversationSwitch(session, id, signal, { manager });
      if (signal.aborted) return;
      onClose();
      toast(t("assistant-assistantchat.segment_done"), "ok");
    } catch (e) {
      if (!signal.aborted) setError(errorText(e));
    } finally {
      submitting.current = false;
      if (!signal.aborted) setBusy(false);
    }
  }

  return (
    <Dialog open={open} title={t("assistant-assistantchat.segment_title")} onClose={() => !busy && onClose()}
      footer={<>
        <Button tone="quiet" disabled={busy} onClick={onClose}>{t("common.cancel")}</Button>
        <Button tone="primary" busy={busy} disabled={!epoch || blocked} onClick={() => void start()}>
          {operation && !busy ? t("personaassistant.retry") : t("assistant-assistantchat.segment_start")}
        </Button>
      </>}>
      <p className="text-[13px] leading-relaxed text-ink-2">
        {direction ? t("assistant-assistantchat.segment_direction") : t("assistant-assistantchat.segment_body")}
      </p>
      <fieldset disabled={Boolean(operation)} className="mt-3 space-y-1 rounded-control bg-inset p-1 shadow-hairline">
        {(["summary", "none"] as const).map((mode) => (
          <label key={mode} className="flex cursor-pointer items-start gap-3 rounded-control px-3 py-2 hover:bg-hover">
            <input type="radio" name="segment-carry" value={mode} checked={carry === mode}
              onChange={() => setCarry(mode)} className="mt-1 accent-accent" />
            <span>
              <span className="block text-[13px] font-medium text-ink">
                {mode === "summary" ? t("assistant-assistantchat.segment_summary") : t("assistant-assistantchat.segment_none")}
              </span>
              <span className="mt-0.5 block text-[12px] leading-relaxed text-ink-3">
                {mode === "summary" ? t("assistant-assistantchat.segment_summary_hint") : t("assistant-assistantchat.segment_none_hint")}
              </span>
            </span>
          </label>
        ))}
      </fieldset>
      {(error || (blocked && !busy)) && <p role="alert" className="mt-3 text-[13px] text-danger">{error || t("assistant-assistantchat.segment_busy")}</p>}
    </Dialog>
  );
}
