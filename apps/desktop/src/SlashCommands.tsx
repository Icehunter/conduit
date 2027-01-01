import { useLocalRouting } from "./LocalRouting";
import SideQuestion from "./SideQuestion";
import CouncilHistory from "./CouncilHistory";
import { HistoryDialog } from "./History";
import { useEffect, useState } from "react";
import { Button, Modal } from "@heroui/react";
import { request } from "./api";
import type { useChat } from "./useChat";
import type { Page } from "./Settings";

type Option = { name: string; description: string };
type Preview = { type: "prompt" | "text"; text: string };
export function useSlashCommands(
  chat: ReturnType<typeof useChat>,
  open: (p: Page, tab?: string) => void,
  show: (t: "summary" | "tools" | "files") => void,
  commands: boolean,
  palette: (v: boolean) => void,
  searchHistory: () => void,
) {
  const router = useLocalRouting(chat);
  const [history, setHistory] = useState<
    "fork" | "export" | "council" | "rewind" | "rename" | "tag" | "btw" | "stats"
  >();
  const [argument, setArgument] = useState("");
  const [options, setOptions] = useState<Option[]>([]);
  const [input, setInput] = useState("");
  const [preview, setPreview] = useState<Preview>();
  const endpoint = "/api/commands?cwd=" + encodeURIComponent(chat.cwd);
  useEffect(() => {
    if (!commands || !chat.cwd) return;
    const ctl = new AbortController();
    request<Option[]>(endpoint, undefined, 8000, ctl.signal)
      .then(setOptions)
      .catch((e) => {
        if (!ctl.signal.aborted) chat.setError(String(e));
      });
    return () => ctl.abort();
  }, [commands, endpoint]);
  useEffect(() => {
    setHistory(undefined);
    setOptions([]);
    setInput("");
    setPreview(undefined);
  }, [endpoint, chat.session?.id]);
  useEffect(() => {
    if (!input) return;
    const ctl = new AbortController();
    request<Preview>(endpoint, { input }, 8000, ctl.signal)
      .then(setPreview)
      .catch((e) => {
        if (!ctl.signal.aborted) {
          chat.setError(String(e));
          setInput("");
        }
      });
    return () => ctl.abort();
  }, [endpoint, input]);
  function focus() {
    requestAnimationFrame(() =>
      document.querySelector<HTMLElement>('[aria-label="Message Conduit"]')?.focus(),
    );
  }
  function insert(text: string) {
    chat.setDraft((old) => (old ? text + " " + old : text));
    focus();
  }
  const local: Record<string, () => void> = {
    clear: chat.newChat,
    "council-history": () => setHistory("council"),
    ...(chat.session && !chat.busy ? { export: () => setHistory("export") } : {}),
    ...(chat.session && !chat.session.remote && !chat.busy ? { fork: () => setHistory("fork") } : {}),
    config: () => open("account"),
    account: () => open("account"),
    providers: () => open("providers"),
    theme: () => open("appearance"),
    keybindings: () => open("keys"),
    plan: () => chat.setPlan(!chat.plan),
    model: () => document.querySelector<HTMLElement>('[aria-label^="Model: "]')?.click(),
    accounts: () => open("providers"),
    login: () => open("providers"),

    "output-style": () => open("runtime"),
    automation: () => open("runtime", "auto"),
    files: () => show("files"),
    search: searchHistory,
  };
  for (const key of ["hooks", "permissions", "memory", "status", "doctor"])
    local[key] = () =>
      open(
        "runtime",
        key === "memory" ? "memory" : ["hooks", "permissions"].includes(key) ? "policy" : "status",
      );
  for (const key of ["diff", "jobs", "tasks", "workflows", "bashes", "context", "usage", "cost"])
    local[key] = () => show("summary");
  for (const key of ["agents", "skills", "mcp", "plugin"]) local[key] = () => show("tools");
  local.models = local.model;
  local.effort = local.model;
  local.resume = local.search;
  local.session = () => show("summary");
  local.stats = local.session;
  local.copy = () => {
    const answer = [...chat.messages].reverse().find((row) => row.role === "assistant" && row.content);
    if (answer) void navigator.clipboard.writeText(answer.content).catch((e) => chat.setError(String(e)));
    else chat.setError("No assistant response to copy.");
  };
  if (chat.session) {
    for (const key of ["cost", "usage", "stats", "session"]) local[key] = () => setHistory("stats");
    local.btw = () => setHistory("btw");
    if (!chat.busy && !chat.session.remote) {
      local.rewind = () => setHistory("rewind");
      if (!chat.session.readOnly) {
        local.rename = () => setHistory("rename");
        local.tag = () => setHistory("tag");
      }
    }
  }
  const actions: Record<string, () => void> = {};
  for (const key of ["local", "local-implement", "local-mode"])
    actions["/" + key] = () => insert("/" + key + " ");
  for (const [key, fn] of Object.entries(local)) actions["/" + key] = fn;
  for (const option of options) {
    if (Object.prototype.hasOwnProperty.call(local, option.name)) continue;
    actions["/" + option.name + " · " + option.description] = () => insert("/" + option.name);
  }
  if (chat.session) {
    actions["/compact · Summarize older turns"] = () => insert("/compact");
    actions["/compact --local · Summarize without a model"] = () => insert("/compact --local");
  }
  function submit() {
    const text = chat.draft.trim();
    if (router.handle(text)) return;
    const [name, ...args] = text.slice(1).split(/\s+/);
    if (text.startsWith("/") && !name.includes("/")) {
      if (["", "help", "commands", "?"].includes(name)) {
        chat.setDraft("");
        palette(true);
        return;
      }
      if (
        ["fork", "export", "rewind", "tag", "rename", "btw"].includes(name) &&
        !Object.prototype.hasOwnProperty.call(local, name)
      ) {
        chat.setError(
          name !== "export" && chat.session?.remote
            ? "This action requires local history."
            : "Open a chat and wait for it to finish first.",
        );
        return;
      }
      if (
        Object.prototype.hasOwnProperty.call(local, name) &&
        (!args.length || ["rewind", "tag", "rename", "btw"].includes(name))
      ) {
        setArgument(args.join(" "));
        chat.setDraft("");
        local[name]();
        return;
      }
      if (name === "compact") {
        if (!chat.session || chat.files.length || /[\n\r\t]/.test(text)) {
          chat.setError("Use /compact in an existing chat without attachments or line breaks.");
          return;
        }
      } else if (name === "council") {
        if (!args.length || !text.startsWith("/council ")) {
          chat.setError("Add a question after /council.");
          return;
        }
      } else {
        setInput(text);
        return;
      }
    }
    if (chat.phase === "running") void chat.enqueue();
    else void chat.send();
  }
  function close() {
    setInput("");
    setPreview(undefined);
    focus();
  }
  const dialog = input && (
    <Modal.Backdrop
      variant="blur"
      isOpen
      onOpenChange={(v) => {
        if (!v) close();
      }}
    >
      <Modal.Container placement="center" size="lg">
        <Modal.Dialog>
          <Modal.Header>
            <Modal.Heading>{preview?.type === "text" ? "RTK savings" : "Review command"}</Modal.Heading>
          </Modal.Header>
          <Modal.Body>
            <pre className="whitespace-pre-wrap wrap-anywhere text-sm">{preview?.text ?? "Loading…"}</pre>
          </Modal.Body>
          <Modal.Footer>
            <Button variant="ghost" onPress={close}>
              Close
            </Button>
            {preview?.type === "prompt" && (
              <Button
                onPress={() => {
                  chat.setDraft((old) => (old.trim() === input ? preview.text : old + "\n" + preview.text));
                  close();
                }}
              >
                Use in draft
              </Button>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
  function closeHistory() {
    setArgument("");
    setHistory(undefined);
    focus();
  }
  const info = chat.session;
  const historyDialog =
    history === "btw" ? (
      info && <SideQuestion cwd={chat.cwd} id={info.id} question={argument} close={closeHistory} />
    ) : history === "stats" ? (
      info && (
        <Modal.Backdrop
          variant="blur"
          isOpen
          onOpenChange={(v) => {
            if (!v) closeHistory();
          }}
        >
          <Modal.Container placement="center" size="sm">
            <Modal.Dialog>
              <Modal.Header>
                <Modal.Heading>Session details</Modal.Heading>
              </Modal.Header>
              <Modal.Body className="gap-3 wrap-anywhere">
                <p>{info.title}</p>
                <p>
                  {info.model} · {chat.messages.length} messages
                </p>
                <p>{info.id}</p>
                {info.desktopCalls && info.desktopUsage ? (
                  <>
                    <p>Recorded desktop usage · {info.desktopCalls} model calls</p>
                    <p>
                      {info.desktopUsage.inputTokens.toLocaleString()} input ·{" "}
                      {info.desktopUsage.outputTokens.toLocaleString()} output tokens
                    </p>
                    <p>
                      {info.desktopUsage.costUSD > 0
                        ? "Estimated cost · $" + info.desktopUsage.costUSD.toFixed(4)
                        : "No price estimate available"}
                    </p>
                  </>
                ) : (
                  <p>No recorded desktop usage yet.</p>
                )}
                <p className="text-xs">
                  Includes foreground calls recorded by this desktop version. Excludes child agents and
                  earlier CLI activity.
                </p>
              </Modal.Body>
              <Modal.Footer>
                <Button variant="ghost" onPress={closeHistory}>
                  Close
                </Button>
              </Modal.Footer>
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>
      )
    ) : history === "council" ? (
      <CouncilHistory cwd={chat.cwd} close={closeHistory} />
    ) : (
      history &&
      chat.session && (
        <HistoryDialog
          kind={history}
          initialValue={argument || undefined}
          onUpdate={(item) => {
            chat.updateHistory(item);
            closeHistory();
          }}
          cwd={chat.cwd}
          item={chat.session}
          close={closeHistory}
          onFork={(fork) => {
            closeHistory();
            chat.addHistory(fork);
            void chat.resume(fork);
          }}
        />
      )
    );
  return { submit, actions, localStatus: router.status, dialog: router.dialog || historyDialog || dialog };
}
