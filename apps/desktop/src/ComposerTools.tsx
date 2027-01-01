import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { Button, Spinner, Surface } from "@heroui/react";
import { Segment } from "@heroui-pro/react";
import { Xmark } from "@gravity-ui/icons";
import { request } from "./api";
import type { useChat } from "./useChat";

type Chat = ReturnType<typeof useChat>;

export function useRecall(chat: Chat) {
  const recall = useRef<{ index: number; prompts: string[]; original: string } | null>(null);
  useEffect(() => {
    recall.current = null;
  }, [chat.session?.id, chat.cwd]);
  useEffect(() => {
    if (!chat.draft) recall.current = null;
  }, [chat.draft]);
  function change(text: string) {
    recall.current = null;
    chat.setDraft(text);
  }
  function key(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.nativeEvent.isComposing) {
      if (event.key === "Enter") event.stopPropagation();
      return;
    }
    if (event.altKey || event.metaKey || event.ctrlKey || event.shiftKey) return;
    const up = event.key === "ArrowUp";
    if (!up && event.key !== "ArrowDown") return;
    const field = event.currentTarget;
    const cursor = field.selectionStart;
    if (
      cursor !== field.selectionEnd ||
      (up ? field.value.slice(0, cursor) : field.value.slice(cursor)).includes("\n")
    )
      return;
    if (!recall.current) {
      if (!up) return;
      const prompts = chat.messages.filter((m) => m.role === "user").map((m) => m.content);
      if (!prompts.length) return;
      recall.current = { index: prompts.length, prompts, original: field.value };
    }
    const state = recall.current;
    state.index = Math.max(0, state.index + (up ? -1 : 1));
    event.preventDefault();
    if (state.index >= state.prompts.length) change(state.original);
    else chat.setDraft(state.prompts[state.index]);
    requestAnimationFrame(() => field.setSelectionRange(field.value.length, field.value.length));
  }
  return { change, key };
}

export function Suggestions({
  chat,
  close,
  change,
}: {
  chat: Chat;
  close: () => void;
  change: (s: string) => void;
}) {
  const [memory, setMemory] = useState("");
  const [suggestion, setSuggestion] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const version = useRef(0);
  useEffect(() => {
    setLoading(false);
    setSuggestion("");
    setError("");
    return () => {
      version.current++;
    };
  }, [chat.draft, chat.cwd, memory]);
  async function suggest() {
    const id = ++version.current;
    setLoading(true);
    setError("");
    try {
      const result = await request<{ suggestion: string }>(
        "/api/suggestions",
        { cwd: chat.cwd, prompt: chat.draft, hindsight: memory === "Hindsight", honcho: memory === "Honcho" },
        23000,
      );
      if (id === version.current) setSuggestion(result.suggestion);
    } catch (e) {
      if (id === version.current) setError(String(e));
    } finally {
      if (id === version.current) setLoading(false);
    }
  }
  return (
    <Surface className="p-3 text-sm [overflow-wrap:anywhere]" role="region" aria-label="Draft suggestion">
      <div className="flex items-center gap-2">
        <strong className="flex-1">Complete draft</strong>
        <Button size="sm" isIconOnly variant="ghost" onPress={close} aria-label="Close suggestion">
          <Xmark />
        </Button>
      </div>
      {suggestion ? (
        <p role="status" className="max-h-32 overflow-auto whitespace-pre-wrap">
          {suggestion}
        </p>
      ) : (
        <p>
          Shares this draft with the Background or Default model.{" "}
          {memory
            ? memory === "Honcho"
              ? "Honcho receives the draft and shares matching past messages from your peer with the model."
              : "Hindsight receives the draft and shares recalled notes with the model."
            : "Attachments and chat history stay out."}
        </p>
      )}
      {error && <p role="alert">{error}</p>}
      <div className="mt-2 flex flex-wrap items-center gap-3">
        <span className="text-sm">Memory</span>
        <Segment
          aria-label="Memory"
          className="mr-auto"
          size="sm"
          isDisabled={loading}
          selectedKey={memory || "off"}
          onSelectionChange={(key) => setMemory(key === "off" ? "" : String(key))}
        >
          <Segment.Item className="text-foreground" id="off">
            Off
          </Segment.Item>
          <Segment.Item className="text-foreground" id="Hindsight">
            Hindsight
          </Segment.Item>
          <Segment.Item className="text-foreground" id="Honcho">
            Honcho
          </Segment.Item>
        </Segment>
        {suggestion ? (
          <Button
            size="sm"
            onPress={() => {
              change(suggestion);
              close();
            }}
          >
            Use draft
          </Button>
        ) : (
          <Button size="sm" isDisabled={loading || !chat.draft.trim()} onPress={suggest}>
            {loading ? <Spinner size="sm" aria-label="Suggesting" /> : "Suggest"}
          </Button>
        )}
      </div>
    </Surface>
  );
}
