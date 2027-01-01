import type { Progress } from "./RunStatus";
import { useEffect, useRef, useState } from "react";
import { open } from "@tauri-apps/plugin-dialog";
import { readFiles, withFiles, displayMessage, type Attachment } from "./attachments";
import { request, RequestRejected, subscribe } from "./api";

export interface Model {
  planUsage?: boolean;
  group?: string;
  efforts?: string[];
  provider: string;
  model: string;
  label: string;
}

interface Session {
  tag?: string;
  readOnly?: boolean;
  desktopCalls?: number;
  desktopUsage?: { inputTokens:number; outputTokens:number; costUSD:number };
  remote?: boolean;
  id: string;
  title: string;
  updatedAt: string;
  model?: string;
  provider?: string;
  running?: boolean;
  pending?: number;
}

interface ComposerState {
  draft: string;
  localTarget: string;
  files: Attachment[];
  plan: boolean;
  effort: string;
}
type Direction = "back" | "forward";
type Trail = Record<Direction, (Session | undefined)[]>;

interface Tool {
  id: string;
  name: string;
  input?: unknown;
  output?: string;
  isError?: boolean;
  pending?: boolean;
}

export interface Message {
  media?: Attachment[];
  attachments?: Attachment[];
  id: string;
  role: "user" | "assistant";
  content: string;
  toolCalls?: Tool[];
}

interface Approval {
  decision?: import("./DecisionCard").Decision;
  requestId: string;
  toolName: string;
  description?: string;
  input?: unknown;
}

export interface Usage {
  input_tokens: number;
  output_tokens: number;
  cache_read_input_tokens?: number;
  cache_creation_input_tokens?: number;
}
interface Queued {
  media?: Attachment[];
  steer?: boolean;
  plan?: boolean;
  id: string;
  content: string;
  effort?: string;
}

type ChatEvent =
  | { type: "run.progress"; progress: Progress }
  | { type: "usage.updated"; usage: Usage }
  | { type: "queue.updated"; media?: Attachment[]; promoted?: boolean; queue?: Queued[]; messageId?: string; content?: string }
  | { type: "message.start"; messageId: string }
  | { type: "message.delta"; messageId: string; text: string }
  | { type: "message.complete"; messageId: string; content?: string }
  | { type: "tool.start"; toolCallId: string; name: string; input?: unknown }
  | { type: "tool.complete"; toolCallId: string; output?: string; isError: boolean }
  | ({ type: "permission.request" } & Approval)
  | { type: "permission.resolved"; requestId: string }
  | { type: "error"; message: string }
  | { type: "session.updated" };

function updateMessages(rows: Message[], event: ChatEvent): Message[] {
  switch (event.type) {
    case "message.start":
      return [...rows, { id: event.messageId, role: "assistant", content: "" }];
    case "message.delta":
    case "message.complete":
      if (!rows.some((row) => row.id === event.messageId)) {
        return [
          ...rows,
          {
            id: event.messageId,
            role: "assistant",
            content: event.type === "message.delta" ? event.text : (event.content ?? ""),
          },
        ];
      }
      return rows.map((row) =>
        row.id !== event.messageId
          ? row
          : {
              ...row,
              content:
                event.type === "message.delta" ? row.content + event.text : (event.content ?? row.content),
            },
      );
    case "tool.start":
      return [
        ...rows,
        {
          id: "tool-" + event.toolCallId,
          role: "assistant",
          content: "",
          toolCalls: [{ id: event.toolCallId, name: event.name, input: event.input, pending: true }],
        },
      ];
    case "tool.complete":
      return rows.map((row) =>
        !row.toolCalls
          ? row
          : {
              ...row,
              toolCalls: row.toolCalls.map((tool) =>
                tool.id !== event.toolCallId
                  ? tool
                  : { ...tool, pending: false, isError: event.isError, output: event.output },
              ),
            },
      );
    default:
      return rows;
  }
}

const list = (cwd: string) => request<Session[]>("/api/sessions?cwd=" + encodeURIComponent(cwd));
const path = (id: string) => "/api/sessions/" + encodeURIComponent(id);
const transcript = async (id: string) =>
  ((await request<Message[]>(path(id) + "/messages", undefined, 10000)) ?? []).map(displayMessage);
type Runs = Record<string, { pending: number }>;
const runs = () => request<Runs>("/api/runs", undefined, 4000);
type Watch = { id: string; runId?: string; controller: AbortController; finish: (error?: Error) => void };
export function useChat() {
  const [cwd, setCwd] = useState("");
  const [models, setModels] = useState<Model[]>([]);
  const [modelIndex, setModelIndex] = useState(0);
  const [effort, setEffort] = useState("");
  const [history, setHistory] = useState<Session[]>([]);
  const [session, setSession] = useState<Session>();
  const [messages, setMessages] = useState<Message[]>([]);
  const [draft, setDraft] = useState("");
  const [localTarget, setLocalTarget] = useState("");
  const [approvals, setApprovals] = useState<Approval[]>([]);
  const [answering, setAnswering] = useState(false);
  const [phase, setPhase] = useState<"loading" | "ready" | "starting" | "running" | "stopping">("loading");
  const [error, setError] = useState("");
  const stream = useRef<Watch | null>(null);
  const view = useRef(0);
  const [plan, setPlan] = useState(false);
  const [run, setRun] = useState<Progress>();
  const [usage, setUsage] = useState<Record<string, Usage>>({});
  const [queue, setQueue] = useState<Queued[]>([]);
  const [queuing, setQueuing] = useState(false);
  const pendingQueues = useRef(new Map<string, AbortController>());
  const [files, setFiles] = useState<Attachment[]>([]);
  const [reading, setReading] = useState(false);
  const [waiting, setWaiting] = useState(false);
  // One unsent new-chat draft and one per visited session. Never persist file
  // contents in local storage or carry a draft over to another workspace.
  const drafts = useRef(new Map<string, ComposerState>());
  const [trail, setTrail] = useState<Trail>({ back: [], forward: [] });
  function visit(item: Session | undefined, direction?: Direction) {
    if (session?.id === item?.id) return;
    const previous = session?.id ?? "";
    const target = item?.id ?? "";
    const saved = drafts.current.get(target);
    drafts.current.delete(target);
    // Restore the destination in the same render as the text, even when the
    // user enabled local mode before typing anything.
    if (draft || files.length || plan || effort || localTarget) {
      drafts.current.set(previous, { draft, files, plan, effort, localTarget });
    }
    setLocalTarget(saved?.localTarget ?? "");
    setPlan(saved?.plan ?? false);
    setDraft(saved?.draft ?? "");
    setFiles(saved?.files ?? []);
    setEffort(saved?.effort ?? "");
    setTrail(({ back, forward }) => ({
      back: direction === "back" ? back.slice(0, -1) : [...back.slice(-49), session],
      forward:
        direction === "back" ? [...forward, session] : direction === "forward" ? forward.slice(0, -1) : [],
    }));
  }
  function navigate(direction: Direction) {
    if (!trail[direction].length) return;
    const item = trail[direction][trail[direction].length - 1];
    if (!item) return showNewChat(direction);
    void resume(history.find((row) => row.id === item.id) ?? item, direction);
  }
  async function addFiles(incoming: File[]) {
    const token = view.current;
    if (reading || !incoming.length) return;
    setReading(true);
    try {
      const added = await readFiles(incoming, files);
      if (view.current === token) setFiles((prev) => [...prev, ...added]);
    } catch (e) {
      if (view.current === token) setError(String(e));
    } finally {
      setReading(false);
    }
  }
  function detach() {
    setRun(undefined);
    ++view.current;
    setQueue([]);
    setQueuing(false);
    stream.current?.controller.abort();
    stream.current = null;
    setApprovals([]);
    setAnswering(false);
    setWaiting(false);
    setError("");
    return view.current;
  }
  function mark(id: string, running: boolean) {
    setHistory((rows) => rows.map((row) => (row.id === id ? { ...row, running, pending: 0 } : row)));
  }

  const busy = phase !== "ready";

  const model = session
    ? (models.find((m) => m.model === session.model && m.provider === session.provider) ??
      (session.model
        ? { model: session.model, label: session.model, provider: session.provider || "", efforts: [] }
        : models[0]))
    : models[modelIndex];
  async function selectModel(m: Model) {
    if (busy || (m.provider === model?.provider && m.model === model?.model)) return;
    const token = ++view.current;
    if (session) {
      setPhase("loading");
      setError("");
      try {
        const selection = { model: m.model, provider: m.provider };
        await request(path(session.id) + "/model", selection);
        if (token !== view.current) return;
        const next = { ...session, ...selection };
        setSession(next);
        setHistory((rows) => rows.map((row) => (row.id === session.id ? next : row)));
      } catch (e) {
        if (token === view.current) setError(String(e));
        return;
      } finally {
        if (token === view.current) setPhase("ready");
      }
    } else setModelIndex(models.indexOf(m));
    setEffort("");
  }
  async function refreshModels() {
    try {
      const catalog = await request<{ models: Model[] }>("/api/models?cwd=" + encodeURIComponent(cwd));
      setModels(catalog.models);
      setModelIndex(0);
      setEffort("");
    } catch (e) {
      setError(String(e));
    }
  }
  function showNewChat(direction?: Direction) {
    if (!cwd) return void load();
    visit(undefined, direction);
    detach();
    setPhase("ready");
    setSession(undefined);
    setMessages([]);
  }

  function forgetChats(ids: Set<string>) {
    if (session && ids.has(session.id)) showNewChat();
    for(const id of ids) {
      drafts.current.delete(id);
      pendingQueues.current.get(id)?.abort();
    }
    const keep = (item: Session | undefined) => !item || !ids.has(item.id);
    setTrail(({back, forward}) => ({back:back.filter(keep),forward:forward.filter(keep)}));
    setHistory((rows)=>rows.filter(keep));
    setSavedQueue((items)=>Object.fromEntries(Object.entries(items).filter(([id])=>!ids.has(id))));
    setUsage((items)=>Object.fromEntries(Object.entries(items).filter(([id])=>!ids.has(id))));
  }

  async function load(directory?: string) {
    const token = detach();
    setPhase("loading");
    try {
      const workspace = directory || localStorage.getItem("conduit.workspace");
      const query = workspace ? "?cwd=" + encodeURIComponent(workspace) : "";
      const catalog = await request<{ models: Model[]; cwd: string }>("/api/models" + query);
      if (token !== view.current) return;
      if (directory) localStorage.setItem("conduit.workspace", directory);
      setCwd(catalog.cwd);
      setModels(catalog.models);
      setModelIndex(0);
      if (catalog.cwd !== cwd) {
        drafts.current.clear();
        setLocalTarget("");
        setTrail({ back: [], forward: [] });
        setPlan(false);
        setDraft("");
        setFiles([]);
        setEffort("");
      } else visit(undefined);
      setSession(undefined);
      setMessages([]);
      setHistory([]);
      const rows = await list(catalog.cwd);
      if (token === view.current) setHistory(rows);
    } catch (e) {
      if (token === view.current) setError(String(e));
    } finally {
      if (token === view.current) setPhase("ready");
    }
  }

  useEffect(() => {
    void load();
    return () => {
      ++view.current;
      stream.current?.controller.abort();
    };
  }, []);

  // Track detached chats without holding an SSE connection per tab. This also
  // reconciles a dropped terminal event without re-reading every transcript.
  const tracking = history.some((row) => row.running) || phase === "running" || phase === "stopping";
  useEffect(() => {
    if (!tracking) return;
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      const watch = stream.current;
      const token = view.current;
      try {
        const active = await runs();
        if (!live || view.current !== token) return;
        setHistory((rows) =>
          rows.map((row) => ({ ...row, running: !!active[row.id], pending: active[row.id]?.pending })),
        );
        if (watch && watch === stream.current && phase !== "starting" && !active[watch.id]) watch.finish();
      } catch (e) {
        if (live && watch && watch === stream.current && phase === "stopping")
          watch.finish(new Error(String(e)));
      } finally {
        if (live) timer = setTimeout(poll, 3000);
      }
    }
    timer = setTimeout(poll, phase === "stopping" ? 350 : 3000);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [tracking, phase]);

  async function chooseFolder() {
    try {
      const folder = await open({ directory: true, multiple: false });
      if (folder && folder !== cwd) await load(folder);
    } catch (e) {
      setError(String(e));
    }
  }

  async function watchTurn(id: string, token: number, onActivity?: () => void) {
    const controller = new AbortController();
    const { signal } = controller;
    let idle: ReturnType<typeof setTimeout>;
    function progress(retryAt = 0) {
      clearTimeout(idle);
      setWaiting(false);
      idle = setTimeout(() => setWaiting(true), 15000 + Math.max(0, retryAt - Date.now()));
    }
    signal.addEventListener("abort", () => clearTimeout(idle), { once: true });
    function finish(error?: Error) {
      if (signal.aborted || token !== view.current) return;
      controller.abort();
      stream.current = null;
      setWaiting(false);
      setApprovals([]);
      setAnswering(false);
      mark(id, !!error);
      setQueue([]);
      setPhase("ready");
      if (error) {
        setError(error.message);
        return;
      }
      // Reconcile in the background. A slow storage backend must not hold
      // the composer or navigation hostage after a model finishes.
      void transcript(id)
        .then((rows) => {
          if (view.current === token) setMessages(rows);
        })
        .catch((e) => {
          if (view.current === token) setError(String(e));
        });
      void list(cwd)
        .then((rows) => {
          if (view.current === token) {
            setHistory(rows);
            setSession((old) => rows.find((r) => r.id === id) ?? old);
          }
        })
        .catch((e) => {
          if (view.current === token) setError(String(e));
        });
    }
    stream.current = { id, controller, finish };
    const handshake = setTimeout(
      () => finish(new Error("Could not open the response stream. Reload this chat to retry.")),
      10000,
    );
    try {
      await subscribe<ChatEvent>(
        id,
        (event) => {
          if (signal.aborted || token !== view.current) return;
          if (onActivity && event.type !== "queue.updated") {
            onActivity();
            onActivity = undefined;
          }
          if (event.type !== "queue.updated") progress(event.type === "run.progress" ? event.progress.retryAt : 0);
          switch (event.type) {
            case "run.progress":
              if (stream.current) stream.current.runId = event.progress.runId;
              setRun(event.progress);
              break;
            case "usage.updated":
              setUsage((prev) => ({ ...prev, [id]: event.usage }));
              break;
            case "queue.updated":
              if (event.promoted) {
                if (stream.current) stream.current.runId = event.messageId;
                setRun(undefined);
              }
              setQueue(event.queue ?? []);
              if (event.messageId && (event.content || event.media?.length)) {
                const row = displayMessage({ id: event.messageId, role: "user", content: event.content ?? "", media: event.media });
                setMessages((rows) => [...rows, row]);
              }
              break;
            case "session.updated":
              finish();
              break;
            case "permission.request":
              setApprovals((queue) => [...queue, event]);
              break;
            case "permission.resolved":
              setApprovals((queue) => queue.filter((a) => a.requestId !== event.requestId));
              break;
            case "error":
              setError(event.message);
              break;
            default:
              setMessages((rows) => updateMessages(rows, event));
          }
        },
        finish,
        signal,
      );
      if (!signal.aborted) progress();
      return signal;
    } finally {
      clearTimeout(handshake);
    }
  }

  async function resume(item: Session, direction?: Direction) {
    if (session?.id === item.id && stream.current) return;
    visit(item, direction);
    const token = detach();
    setPhase("loading");
    setSession(item);
    setMessages([]);
    try {
      // Do not block Stop or permission prompts on the history store.
      const saved = transcript(item.id).catch((error) => ({ error }));
      const running = await runs().then(
        (active) => !!active[item.id],
        () => item.running,
      );
      if (token !== view.current) return;
      const signal = running ? await watchTurn(item.id, token) : undefined;
      if (signal?.aborted || token !== view.current) return;
      if (signal) {
        mark(item.id, true);
        setPhase("running");
        // A missed terminal frame is reconciled by the regular run poll.
      }
      const rows = await saved;
      if (token !== view.current || signal?.aborted) return;
      if ("error" in rows) setError("Could not load earlier messages. " + String(rows.error));
      else {
        const seen = new Set(rows.map((row) => row.id));
        setMessages((live) => [...rows, ...live.filter((row) => !seen.has(row.id))]);
      }
      if (!signal) {
        mark(item.id, false);
        setPhase("ready");
      }
    } catch (e) {
      if (token !== view.current) return;
      detach();
      setError(String(e));
      setPhase("ready");
    }
  }

  function bindAcknowledgement(signal: AbortSignal, id: string) {
    const watch = stream.current;
    if (watch && watch.controller.signal === signal && !signal.aborted) watch.runId ??= id;
  }

  async function send() {
    const prompt = draft.trim();
    if ((!prompt && !files.length) || busy || reading || stream.current || !cwd) return;
    const token = detach();
    setPhase("starting");
    let current = session;
    let posted = false;
    let observed = false;
    try {
      if (!current) {
        const choice = models[modelIndex];
        const { id, remote } = await request<{ id: string; remote?: boolean }>(
          "/api/sessions",
          { cwd, provider: choice?.provider, model: choice?.model },
          10000,
        );
        if (token !== view.current) return;
        current = {
          id, remote,
          title: prompt || files[0]?.name,
          model: choice?.model,
          provider: choice?.provider,
          updatedAt: new Date().toISOString(),
        };
        setTrail((prev) => ({ back: prev.back, forward: [] }));
        setSession(current);
        setHistory((rows) => [current!, ...rows]);
      }
      const { id } = current;
      const signal = await watchTurn(id, token, () => {
        observed = true;
        setPhase((state) => (state === "starting" ? "running" : state));
      });
      if (signal.aborted) return;
      setMessages([
        ...messages,
        { role: "user", content: prompt, id: "sending-" + token, attachments: files },
      ]);
      setDraft("");
      setFiles([]);
      posted = true;
      mark(id, true);
      const ack = await request<{messageId:string}>(
        path(id) + "/messages",
        {
          plan,
          content: withFiles(prompt, files),
          media: files.filter(f => f.data),
          effort: model?.efforts?.includes(effort) ? effort : undefined,
        },
        10000,
      );
      bindAcknowledgement(signal, ack.messageId);
      if (!signal.aborted) setPhase((state) => (state === "starting" ? "running" : state));
    } catch (e) {
      if (token !== view.current) return;
      // A lost HTTP acknowledgement must not undo a confirmed streaming or
      // completed turn. Never retry a POST automatically.
      if (posted && current && !(e instanceof RequestRejected)) {
        if (observed) return;
        const active = await runs().catch(() => undefined);
        if (observed || token !== view.current) return;
        if (active?.[current.id] && stream.current) {
          setPhase("running");
          return;
        }
        const saved = await transcript(current.id).catch(() => undefined);
        if (observed || token !== view.current) return;
        if (
          !active ||
          !saved ||
          saved.some(
            (row) =>
              row.role === "user" && row.content === prompt && !messages.some((prior) => prior.id === row.id),
          )
        ) {
          detach();
          if (saved) setMessages(saved);
          mark(current.id, !active || !!active[current.id]);
          setPhase("ready");
          setError("Delivery was interrupted. Check this chat before resending.");
          return;
        }
      }
      detach();
      if (posted) {
        setMessages(messages);
        setDraft(draft);
        setFiles(files);
      }
      if (current) mark(current.id, false);
      setError(String(e));
      setPhase("ready");
    }
  }

  async function enqueue() {
    const prompt = draft.trim();
    if (!session || phase !== "running" || (!prompt && !files.length) || queuing || reading) return;
    const token = view.current;
    const controller = new AbortController();
    if (pendingQueues.current.has(session.id)) return;
    pendingQueues.current.set(session.id, controller);
    setQueuing(true);
    try {
      await request(
        path(session.id) + "/queue",
        {
          plan,
          content: withFiles(prompt, files),
          media: files.filter(f => f.data),
          effort: model?.efforts?.includes(effort) ? effort : undefined,
        },
        10000,
        controller.signal,
      );
      if (token !== view.current) {
        // The user switched chats while the queue request was in flight.
        const parked = drafts.current.get(session.id);
        if (parked && parked.files === files) {
          parked.files = [];
          if (parked.draft === draft) parked.draft = "";
        }
        return;
      }
      setDraft((prev) => (prev === draft ? "" : prev));
      setFiles((prev) => prev.filter((file) => !files.includes(file)));
      // The previous turn may have ended just before admission.
      if (!stream.current) await resume(session);
    } catch (e) {
      if (token === view.current && !controller.signal.aborted) setError(String(e));
    } finally {
      pendingQueues.current.delete(session.id);
      if (token === view.current) setQueuing(false);
    }
  }
  async function cancelQueued(id: string) {
    if (!session) return;
    const token = view.current;
    try {
      await request(path(session.id) + "/queue/" + encodeURIComponent(id) + "/cancel", {}, 5000);
    } catch (e) {
      if (token === view.current) setError(String(e));
    }
  }
  const [savedQueue, setSavedQueue] = useState<Record<string, Queued[]>>({});
  function restoreItem(item: Queued, dismiss = false) {
    if (!session) return;
    if (!dismiss) {
      if (draft || files.length) return;
      const row = displayMessage({ id: item.id, role: "user", content: item.content, media: item.media });
      setDraft(row.content);
      setFiles(row.attachments ?? []);
      setPlan(!!item.plan);
      setEffort(item.effort ?? "");
    }
    const id = session.id;
    setSavedQueue((old) => ({ ...old, [id]: old[id].filter((q) => q.id !== item.id) }));
  }
  async function stop(keep = false) {
    const watch = stream.current;
    if (!watch || phase !== "running") return;
    pendingQueues.current.get(watch.id)?.abort();
    setPhase("stopping");
    // Acknowledgement means cancellation was requested, not that a final
    // frame will arrive. Keep the partial response visible on timeout.
    const deadline = setTimeout(
      () =>
        watch.finish(
          new Error(
            "Stop hasn’t been confirmed. Reopen this chat to check its status or start another chat.",
          ),
        ),
      4000,
    );
    watch.controller.signal.addEventListener("abort", () => clearTimeout(deadline), { once: true });
    try {
      const params = new URLSearchParams();
      if (keep) params.set("keep", "1");
      params.set("runId", watch.runId ?? "");
      const saved = await request<Queued[]>(path(watch.id) + "/stop?" + params, {}, 3500);
      if (keep && saved?.length) {
        setSavedQueue((old) => ({ ...old, [watch.id]: [...(old[watch.id] ?? []), ...saved] }));
      }
    } catch (e) {
      if (e instanceof RequestRejected && e.code === "stale_run" && !watch.controller.signal.aborted) {
        clearTimeout(deadline);
        setPhase("running");
        setError("The previous turn finished before Stop arrived. The next turn is still running.");
        return;
      }
      watch.finish(new Error("Could not confirm cancellation. " + String(e)));
    }
  }

  async function answer(behavior: "allow" | "deny", answers: string[] = [], reason = "") {
    if (!session || !approvals.length || answering) return;
    const token = view.current;
    setAnswering(true);
    try {
      await request(
        path(session.id) + "/permissions/" + encodeURIComponent(approvals[0].requestId),
        { behavior, answers, reason, runId: approvals[0].decision?.runId },
        10000,
      );
    } catch (e) {
      if (token === view.current) setError(String(e));
    } finally {
      if (token === view.current) setAnswering(false);
    }
  }
  return {
    cwd,
    models,
    model,
    selectModel,
    effort,
    setEffort,
    refreshModels,
    history,
    forgetChats,
    updateHistory: (item: Session) => {
      setSession((prev)=>prev?.id===item.id ? {...prev,...item}:prev);
      setHistory((rows)=>rows.map(row=>row.id===item.id ? {...row,...item}:row));
    },
    addHistory: (item: Session) => setHistory((rows) => [item, ...rows.filter((row) => row.id !== item.id)]),
    session,
    messages,
    draft,
    setDraft,
    localTarget,
    setLocalTarget,
    approval: approvals[0],
    answering,
    phase,
    error,
    setError,
    busy,
    newChat: () => showNewChat(),
    navigate,
    canGoBack: !!trail.back.length,
    canGoForward: !!trail.forward.length,
    chooseFolder,
    switchFolder: load,
    resume,
    send,
    stop: () => stop(),
    stopAndKeep: () => stop(true),
    kept: session ? (savedQueue[session.id] ?? []) : [],
    restoreItem,
    answer,
    files,
    reading,
    addFiles,
    removeFile: (index: number) => setFiles((rows) => rows.filter((_, i) => i !== index)),
    plan,
    setPlan,
    run,
    usage: session && usage[session.id],
    queue,
    enqueue,
    queuing,
    cancelQueued,
    waiting,
    reload: () => load(cwd),
  };
}
