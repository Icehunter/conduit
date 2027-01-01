import { useEffect, useLayoutEffect, useRef, useState } from "react";

// AppLayout's percentage auto-save records a collapsed pane as zero. Keep
// expanded pixel widths separately so closing a pane doesn't erase its size.
const key = "conduit.workspace.v1";
const compact = "(width < 64rem)";
function readLayout(): Partial<{ history: boolean; context: boolean; left: number; right: number }> {
  try {
    return JSON.parse(localStorage.getItem(key) || "{}") ?? {};
  } catch {
    return {};
  }
}

// AppLayout controls the final flex weights. Interpolate them only during
// toggles so pointer and keyboard resizing still track the handle directly.
function usePaneSlide(
  history: boolean,
  context: boolean,
  overlay: boolean,
  widths: { left: number; right: number },
) {
  const moving = useRef(new Set<string>());
  const previous = useRef({ history, context, overlay });
  useLayoutEffect(() => {
    const from = previous.current;
    previous.current = { history, context, overlay };
    if (overlay || from.overlay || matchMedia("(prefers-reduced-motion: reduce)").matches) {
      moving.current.clear();
      return;
    }
    const panes = [
      ["app-layout-sidebar", history !== from.history, widths.left],
      ["app-layout-aside", context !== from.context, widths.right],
    ] as const;
    const cleanup: (() => void)[] = [];
    for (const [id, changed, width] of panes) {
      const panel = document.getElementById(id);
      const clip = panel?.firstElementChild as HTMLElement | null;
      const content = clip?.querySelector("aside");
      if (!panel || !clip || !content || (!changed && !moving.current.has(id))) continue;
      moving.current.add(id);
      panel.dataset.sliding = "";
      // Hold the content against the moving edge. Its controls move together
      // instead of reflowing into narrower columns on every animation frame.
      const overflow = clip.style.overflow;
      clip.style.overflow = "clip";
      const fixed = {
        position: "relative",
        left: id === "app-layout-sidebar" ? `calc(100% - ${width}px)` : "0px",
        minWidth: width + "px",
        visibility: "visible",
        translate: "none",
      };
      const hold = content.animate([fixed, fixed], { duration: 200, fill: "both" });
      cleanup.push(() => {
        delete panel.dataset.sliding;
        clip.style.overflow = overflow;
        hold.cancel();
      });
    }
    if (!cleanup.length) return;
    const group = document.getElementById("app-layout-main")?.parentElement;
    group?.querySelectorAll<HTMLElement>(":scope > [data-panel]").forEach((panel) => {
      panel.style.transition = "flex-grow 200ms cubic-bezier(.2,0,0,1)";
      cleanup.push(() => panel.style.removeProperty("transition"));
    });
    const finish = () => cleanup.splice(0).forEach((fn) => fn());
    const timer = window.setTimeout(() => {
      moving.current.clear();
      finish();
    }, 235);
    return () => {
      clearTimeout(timer);
      finish();
    };
  }, [history, context, overlay, widths]);
}

export function useWorkspaceLayout() {
  const [layout] = useState(() => {
    const saved = readLayout();
    return {
      history: typeof saved.history === "boolean" ? saved.history : true,
      context: typeof saved.context === "boolean" ? saved.context : matchMedia("(min-width:1320px)").matches,
      left:
        typeof saved.left === "number" && Number.isFinite(saved.left) && saved.left >= 220 ? saved.left : 260,
      right:
        typeof saved.right === "number" && Number.isFinite(saved.right) && saved.right >= 288
          ? saved.right
          : 340,
    };
  });
  const last = useRef({ ...layout });
  const [historyOpen, setHistoryOpen] = useState(layout.history);
  const [contextOpen, setContextOpen] = useState(() => !matchMedia(compact).matches && layout.context);
  const [overlay, setOverlay] = useState(() => matchMedia(compact).matches);

  usePaneSlide(historyOpen, contextOpen, overlay, last.current);

  useEffect(() => {
    const media = matchMedia(compact);
    function resize() {
      setOverlay(media.matches);
      setContextOpen(!media.matches && last.current.context);
    }
    media.addEventListener("change", resize);
    return () => media.removeEventListener("change", resize);
  }, [layout]);

  useEffect(() => {
    // AppLayout gives both separators the same default accessible name.
    document
      .querySelector("#app-layout-sidebar + [data-slot=resizable-handle]")
      ?.setAttribute("aria-label", "Resize chat history");
    document.querySelector(".app-layout__aside-handle")?.setAttribute("aria-label", "Resize context");
    if (overlay) return;
    const layout = last.current;
    layout.history = historyOpen;
    layout.context = contextOpen;
    function save() {
      try {
        localStorage.setItem(key, JSON.stringify(layout));
      } catch {
        // Resizing still works when local storage is unavailable.
      }
    }
    save();
    let timer: number | undefined;
    const observer = new ResizeObserver((entries) => {
      for (const entry of entries) {
        if (entry.target.hasAttribute("data-sliding")) continue;
        const width = Math.round(entry.contentRect.width);
        if (entry.target.id === "app-layout-sidebar" && width >= 220) layout.left = width;
        if (entry.target.id === "app-layout-aside" && width >= 288) layout.right = width;
      }
      clearTimeout(timer);
      timer = window.setTimeout(save, 120);
    });
    for (const id of ["app-layout-sidebar", "app-layout-aside"]) {
      const panel = document.getElementById(id);
      if (panel) observer.observe(panel);
    }
    window.addEventListener("pagehide", save);
    return () => {
      observer.disconnect();
      clearTimeout(timer);
      window.removeEventListener("pagehide", save);
      save();
    };
  }, [layout, overlay, historyOpen, contextOpen]);
  return { historyOpen, setHistoryOpen, contextOpen, setContextOpen, overlay, layout };
}
