import { FloatingToc } from "@heroui-pro/react";
import { useEffect, useRef, useState } from "react";
import type { Message } from "./useChat";

export default function TurnBar({ messages }: { messages: Message[] }) {
  const nav = useRef<HTMLElement>(null);
  const turns = messages.filter((m) => m.role === "user");
  const [active, setActive] = useState("");
  const [open, setOpen] = useState(false);
  // The server can replace a pending prompt ID without changing the turn count.
  const turnIds = JSON.stringify(turns.map((turn) => turn.id));
  useEffect(() => {
    const container = nav.current?.parentElement;
    if (!container) return;
    const visible = new Set<Element>();
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        if (entry.isIntersecting) visible.add(entry.target);
        else visible.delete(entry.target);
      }
      const current = [...visible].sort(
        (a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top,
      )[0];
      if (current) setActive(current.id);
    });
    container.querySelectorAll("[data-chat-turn]").forEach((el) => observer.observe(el));
    return () => observer.disconnect();
  }, [turnIds]);

  function jump(id: string) {
    setOpen(false);
    const node = document.getElementById(id);
    node?.focus({ preventScroll: true });
    node?.scrollIntoView({
      block: "start",
      behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "instant" : "smooth",
    });
  }

  if (turns.length < 2) return null;
  return (
    <nav ref={nav} aria-label="Chat timeline" className="min-h-0 shrink-0 py-6">
      <FloatingToc placement="left" open={open} onOpenChange={setOpen}>
        <FloatingToc.Trigger aria-label="Browse prompts" className="max-h-full overflow-y-auto">
          {turns.map((row) => (
            <FloatingToc.Bar key={row.id} active={active === "turn-" + row.id} className="shrink-0" />
          ))}
        </FloatingToc.Trigger>
        <FloatingToc.Content aria-label="Chat prompts" className="max-w-72">
          {turns.map((row, i) => {
            const id = "turn-" + row.id;
            const title = (row.content.trim() || row.attachments?.[0]?.name || "Attachment").slice(0, 96);
            return (
              <FloatingToc.Item
                key={id}
                active={active === id}
                aria-current={active === id ? "step" : undefined}
                className="truncate"
                onClick={() => jump(id)}
              >
                {i + 1} · {title}
              </FloatingToc.Item>
            );
          })}
        </FloatingToc.Content>
      </FloatingToc>
    </nav>
  );
}
