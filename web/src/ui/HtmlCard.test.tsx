// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const hostMocks = vi.hoisted(() => ({
  claimSlot: vi.fn(),
  releaseSlot: vi.fn(),
  runCard: vi.fn(),
}));

vi.mock("../lib/html-runtime/host", () => ({
  claimSlot: hostMocks.claimSlot,
  releaseSlot: hostMocks.releaseSlot,
  runCard: hostMocks.runCard,
}));

import { t } from "../i18n";
import HtmlCard from "./HtmlCard";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class MockIntersectionObserver {
  private cb: IntersectionObserverCallback;
  constructor(cb: IntersectionObserverCallback) {
    this.cb = cb;
  }
  observe(target: Element) {
    this.cb([{ isIntersecting: true, target } as IntersectionObserverEntry], this as unknown as IntersectionObserver);
  }
  unobserve() {}
  disconnect() {}
  takeRecords() {
    return [];
  }
}

describe("HtmlCard portal recovery actions and untitled fallback title", () => {
  let host: HTMLDivElement;
  let root: Root;
  const origInnerWidth = window.innerWidth;
  const origIO = globalThis.IntersectionObserver;

  beforeEach(() => {
    vi.clearAllMocks();
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 1280 });
    globalThis.IntersectionObserver = MockIntersectionObserver as unknown as typeof IntersectionObserver;
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    host.remove();
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: origInnerWidth });
    globalThis.IntersectionObserver = origIO;
  });

  const baseProps = {
    conversation: "conv-1",
    cardKey: "card-1",
    version: 1,
    page: "main",
    fallback: "Fallback summary text",
  };

  it("renders only the portal header Run button when queued in side_panel or fullscreen", async () => {
    hostMocks.claimSlot.mockReturnValue(null);

    for (const mode of ["side_panel", "fullscreen"] as const) {
      await act(async () => {
        root.render(
          <HtmlCard
            {...baseProps}
            item={{ kind: "html", html: "<p>hello</p>" } as never}
            displayMode={mode}
          />,
        );
      });

      const portal = document.body.querySelector<HTMLElement>(`[data-card-display-portal="${mode}"]`);
      expect(portal).not.toBeNull();
      expect(portal?.querySelector("[data-html-recovery]")).toBeNull();

      const runLabel = t("ui-htmlcard.run");
      const runButtons = [...(portal?.querySelectorAll("button") ?? [])].filter(
        (btn) => btn.textContent?.trim() === runLabel,
      );
      expect(runButtons).toHaveLength(1);
    }
  });

  it("renders only the portal header Run again button when stopped in fullscreen", async () => {
    hostMocks.claimSlot.mockReturnValue({ id: "slot-1" });
    hostMocks.runCard.mockImplementation((opts: { onState: (s: { kind: string; reason?: string }) => void }) => {
      queueMicrotask(() => opts.onState({ kind: "stopped", reason: "crash" }));
      return { stop: vi.fn() };
    });

    await act(async () => {
      root.render(
        <HtmlCard
          {...baseProps}
          item={{ kind: "html", html: "<p>hello</p>" } as never}
          displayMode="fullscreen"
        />,
      );
    });
    await act(async () => {
      await Promise.resolve();
    });

    const portal = document.body.querySelector<HTMLElement>('[data-card-display-portal="fullscreen"]');
    expect(portal).not.toBeNull();
    expect(portal?.querySelector("[data-html-recovery]")).toBeNull();

    const retryLabel = t("ui-htmlcard.retry");
    const retryButtons = [...(portal?.querySelectorAll("button") ?? [])].filter(
      (btn) => btn.textContent?.trim() === retryLabel,
    );
    expect(retryButtons).toHaveLength(1);
  });

  it("preserves the inline recovery action bar when queued in inline mode", async () => {
    hostMocks.claimSlot.mockReturnValue(null);

    await act(async () => {
      root.render(
        <HtmlCard
          {...baseProps}
          item={{ kind: "html", html: "<p>hello</p>" } as never}
          displayMode="inline"
        />,
      );
    });

    const recovery = host.querySelector<HTMLElement>("[data-html-recovery]");
    expect(recovery).not.toBeNull();
    const runLabel = t("ui-htmlcard.run");
    const runButtons = [...(recovery?.querySelectorAll("button") ?? [])].filter(
      (btn) => btn.textContent?.trim() === runLabel,
    );
    expect(runButtons).toHaveLength(1);
  });

  it("uses the mode-neutral frame label for untitled cards in side_panel mode", async () => {
    hostMocks.claimSlot.mockReturnValue(null);

    await act(async () => {
      root.render(
        <HtmlCard
          {...baseProps}
          item={{ kind: "html", html: "<p>hello</p>" } as never}
          displayMode="side_panel"
        />,
      );
    });

    const expectedTitle = t("ui-htmlcard.frame");
    const fullscreenLabel = t("ui-htmlcard.mode_fullscreen");
    expect(expectedTitle).not.toBe(fullscreenLabel);

    const portal = document.body.querySelector<HTMLElement>('[data-card-display-portal="side_panel"]');
    expect(portal).not.toBeNull();
    expect(portal?.getAttribute("aria-label")).toBe(expectedTitle);
    const portalTitleEl = portal?.querySelector(".p-frosted-panel-head span");
    expect(portalTitleEl?.textContent).toBe(expectedTitle);

    const inlinePlaceholderTitle = host.querySelector('[data-assistant-card="html"] .truncate');
    expect(inlinePlaceholderTitle?.textContent).toBe(expectedTitle);
  });
});
