import { type ReactNode, useEffect, useRef, useState, useSyncExternalStore } from "react";
import {
  Avatar,
  Switch,
  Button,
  Dropdown,
  Form,
  Input,
  Label,
  Modal,
  SearchField,
  Spinner,
  TextField,
} from "@heroui/react";
import { ContextMenu, Sidebar, useSidebar } from "@heroui-pro/react";
import {
  Archive,
  CircleFill,
  Copy,
  Eye,
  TrashBin,
  ArrowDownToLine,
  CodeFork,
  ArrowRotateLeft,
  Tag,
  ArrowUpFromSquare,
  ChevronDown,
  Person,
  Ellipsis,
  CodeCompare,
  Folder,
  FolderOpen,
  Comment,
  LayoutSideContentLeft,
  Pencil,
  Pin,
  PinSlash,
  Plus,
  Gear,
  ShieldCheck,
  Sliders,
  Wrench,
  Xmark,
} from "@gravity-ui/icons";
import { request } from "./api";
import type { Page } from "./Settings";
import type { SetupGate } from "./types";
import type { useChat } from "./useChat";

type Chat = ReturnType<typeof useChat>;
type Session = Chat["history"][number];
interface Props {
  extras?: ReactNode;
  showChat: () => void;
  inPane: boolean;
  chat: Chat;
  gate: SetupGate;
  open: (p: Page) => void;
  onTools: () => void;
  onReview: () => void;
}

interface LabelState {
  label?: string;
  pinned?: boolean;
  archived?: boolean;
  unread?: boolean;
}
interface HistoryPreferences {
  projects: string[];
  chats: Record<string, LabelState>;
}

// Local metadata only. Never copy chat messages or generated titles into browser storage.
const key = "conduit.history";
function read(): HistoryPreferences {
  try {
    const prefs = JSON.parse(localStorage.getItem(key) || "null");
    if (
      Array.isArray(prefs?.projects) &&
      prefs.projects.every((p: unknown) => typeof p === "string") &&
      prefs.chats &&
      typeof prefs.chats === "object" &&
      Object.values(prefs.chats).every(
        (value) =>
          value && typeof value === "object" && (!("label" in value) || typeof value.label === "string"),
      )
    )
      return prefs;
  } catch {
    /* An invalid preference must not prevent chat startup. */
  }
  return { projects: [], chats: {} };
}
let preferences = read();
const listeners = new Set<() => void>();
function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
const snapshot = () => preferences;
function save(next: HistoryPreferences) {
  preferences = next;
  try {
    localStorage.setItem(key, JSON.stringify(next));
  } catch {
    /* Keep changes for this window when storage is unavailable. */
  }
  listeners.forEach((listener) => listener());
}
function update(id: string, change: LabelState) {
  const chats = { ...preferences.chats };
  chats[id] = { ...chats[id], ...change };
  if (!chats[id].pinned && !chats[id].archived && !chats[id].label && !chats[id].unread) delete chats[id];
  save({ ...preferences, chats });
}
function labelFor(item: Session, chats: HistoryPreferences["chats"]) {
  return chats[item.id]?.label || item.title || "Untitled chat";
}
export function useChatLabel(session?: Session) {
  const prefs = useSyncExternalStore(subscribe, snapshot);
  return session ? labelFor(session, prefs.chats) : "New chat";
}

const projectName = (path: string) => path.split(/[\\/]/).filter(Boolean).pop() || path;
function chatItems(chat: Chat, item: Session, custom: LabelState, action: (kind: HistoryAction) => void) {
  const actions = [
    {
      id: "copy",
      label: "Copy chat title",
      icon: Copy,
      run: () => {
        void navigator.clipboard
          .writeText(labelFor(item, preferences.chats))
          .catch(() => chat.setError("Could not copy the chat title."));
      },
    },
    {
      id: "unread",
      label: custom.unread ? "Mark as read" : "Mark as unread",
      icon: Eye,
      run: () => update(item.id, { unread: !custom.unread }),
    },
    { id: "fork", label: "Fork chat", icon: CodeFork, run: () => action("fork") },
    { id: "export", label: "Export Markdown", icon: ArrowDownToLine, run: () => action("export") },
    { id: "rewind", label: "Rewind in new chat", icon: ArrowRotateLeft, run: () => action("rewind") },
    { id: "tag", label: "Tag chat", icon: Tag, run: () => action("tag") },
    { id: "rename", label: "Rename", icon: Pencil, run: () => action("rename") },
    {
      id: "pin",
      label: custom.pinned ? "Unpin" : "Pin",
      icon: custom.pinned ? PinSlash : Pin,
      run: () => update(item.id, { pinned: !custom.pinned, archived: false }),
    },
    {
      id: "archive",
      label: custom.archived ? "Restore" : "Archive",
      icon: custom.archived ? ArrowUpFromSquare : Archive,
      run: () => update(item.id, { archived: !custom.archived, pinned: false }),
    },
    { id: "delete", label: "Delete chat", icon: TrashBin, run: () => action("delete") },
  ];
  return actions
    .filter(({ id }) => {
      if (id === "delete" || id === "rename" || id === "tag")
        return !item.running && !item.readOnly && !item.remote;
      if (id === "fork" || id === "rewind") return !item.running && !item.remote;
      if (id === "export") return !item.running;
      return true;
    })
    .map((action) => (
      <Dropdown.Item
        variant={action.id === "delete" ? "danger" : undefined}
        key={action.id}
        id={action.id}
        textValue={action.label}
        onAction={action.run}
      >
        <action.icon />
        <Label>{action.label}</Label>
      </Dropdown.Item>
    ));
}

export function ChatMenu({ chat, item, children }: { chat: Chat; item: Session; children: ReactNode }) {
  const { chats } = useSyncExternalStore(subscribe, snapshot);
  const [kind, setKind] = useState<HistoryAction>();
  const close = () => setKind(undefined);
  const live = chat.history.find((row) => row.id === item.id) ?? item;
  return (
    <>
      <Dropdown>
        <Button
          size="sm"
          variant="ghost"
          className="min-w-0 max-w-full justify-start"
          aria-label={"Chat options for " + labelFor(live, chats)}
        >
          <span className="truncate">{children}</span>
          <ChevronDown />
        </Button>
        <Dropdown.Popover placement="bottom start">
          <Dropdown.Menu aria-label="Chat actions">
            {chatItems(chat, live, chats[item.id] ?? {}, setKind)}
          </Dropdown.Menu>
        </Dropdown.Popover>
      </Dropdown>
      {kind === "delete" ? (
        <DeleteDialog chat={chat} item={live} close={close} />
      ) : (
        kind && (
          <HistoryDialog
            item={live}
            kind={kind}
            cwd={chat.cwd}
            close={close}
            onUpdate={chat.updateHistory}
            onFork={(fork) => {
              close();
              chat.addHistory(fork);
              void chat.resume(fork);
            }}
          />
        )
      )}
    </>
  );
}

function DeleteDialog({ chat, item, close }: { chat: Chat; item?: Session; close: () => void }) {
  const { cwd } = chat;
  const [removeUploads, setRemove] = useState(false);
  const [removeChats, setRemoveChats] = useState(!!item);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const targets = (item ? [item] : chat.history).filter((row) => !row.remote && !row.readOnly);
  const blocked = removeChats && targets.some((row) => row.running || row.pending);
  async function submit() {
    if (busy || blocked) return;
    setBusy(true);
    setError("");
    const deleted = new Set<string>();
    let complete = false;
    try {
      if (removeChats)
        for (const row of targets) {
          await request("/api/sessions/" + encodeURIComponent(row.id) + "/delete", { cwd, removeUploads });
          deleted.add(row.id);
        }
      complete = true;
    } catch (e) {
      setError((deleted.size ? deleted.size + " chats deleted. " : "") + String(e));
    } finally {
      if (deleted.size) chat.forgetChats(deleted);
      const chats = { ...preferences.chats };
      deleted.forEach((id) => delete chats[id]);
      save({
        chats,
        projects:
          complete && !item ? preferences.projects.filter((path) => path !== cwd) : preferences.projects,
      });
      if (complete && !item && localStorage.getItem("conduit.workspace") === cwd)
        localStorage.removeItem("conduit.workspace");
      setBusy(false);
    }
    if (complete) close();
  }
  return (
    <Modal.Backdrop
      isOpen
      variant="blur"
      isDismissable={!busy}
      isKeyboardDismissDisabled={busy}
      onOpenChange={(open) => {
        if (!open && !busy) close();
      }}
    >
      <Modal.Container size="sm" placement="center">
        <Modal.Dialog>
          <Modal.Header>
            <Modal.Heading>{item ? "Delete chat?" : "Remove project?"}</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            <p className="font-medium wrap-anywhere">{item ? labelFor(item, preferences.chats) : cwd}</p>
            {!item && (
              <>
                <p>
                  Remove this project from recents. The folder stays open until you switch projects. Original
                  files and read-only chats stay intact.
                </p>
                {targets.length > 0 && (
                  <Switch isSelected={removeChats} isDisabled={busy} onChange={setRemoveChats}>
                    <Switch.Content>
                      <Switch.Control>
                        <Switch.Thumb />
                      </Switch.Control>
                      <Label>
                        Delete {targets.length} local {targets.length === 1 ? "chat" : "chats"}, including
                        archived chats
                      </Label>
                    </Switch.Content>
                  </Switch>
                )}
              </>
            )}
            {removeChats && (
              <>
                <p>
                  Deletion is permanent. Unsent drafts and scheduled follow-ups for deleted chats will also be
                  removed.
                </p>
                <Switch isSelected={removeUploads} isDisabled={busy} onChange={setRemove}>
                  <Switch.Content>
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                    <Label>Also delete chat uploads</Label>
                  </Switch.Content>
                </Switch>
                <p className="text-sm text-muted">
                  {removeUploads
                    ? "Uploaded copies in these chats will be deleted."
                    : "Visible uploads, including images and PDFs, will be kept locally in Space."}{" "}
                  Original files stay on disk.
                </p>
              </>
            )}
            {blocked && <p role="alert">Stop running chats before deleting them.</p>}
            {error && (
              <p role="alert" className="text-danger wrap-anywhere">
                {error}
              </p>
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button autoFocus variant="ghost" isDisabled={busy} onPress={close}>
              Cancel
            </Button>
            <Button variant="danger" isPending={busy} isDisabled={blocked} onPress={() => void submit()}>
              {item ? "Delete chat" : removeChats ? "Remove and delete chats" : "Remove project"}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

function ChatRow({
  chat,
  item,
  custom,
  active,
  resume,
  action,
}: {
  item: Session;
  chat: Chat;
  custom: LabelState;
  active: boolean;
  resume: () => void;
  action: (kind: HistoryAction) => void;
}) {
  const title = custom.label || item.title || "Untitled chat";
  const items = chatItems(chat, item, custom, action);
  return (
    <div className="group grid grid-cols-[minmax(0,1fr)_auto] items-center gap-1 py-0.5">
      <ContextMenu>
        <ContextMenu.Trigger className="min-w-0">
          <Button
            data-history-row=""
            size="sm"
            variant={active ? "secondary" : "ghost"}
            className="w-full min-w-0 justify-start text-foreground"
            aria-current={active ? "page" : undefined}
            onPress={resume}
          >
            {item.pending ? (
              <ShieldCheck aria-label="Needs approval" />
            ) : item.running ? (
              <Spinner size="sm" aria-label="In progress" />
            ) : custom.unread ? (
              <CircleFill aria-label="Unread" className="text-accent" />
            ) : custom.pinned ? (
              <Pin className="text-muted" />
            ) : (
              <Comment className="text-muted" />
            )}
            <span className="truncate" title={item.tag ? "#" + item.tag + " · " + title : title}>
              {item.tag && "#" + item.tag + " · "}
              {title}
            </span>
          </Button>
        </ContextMenu.Trigger>
        <ContextMenu.Popover>
          <ContextMenu.Menu aria-label="Chat actions">{items}</ContextMenu.Menu>
        </ContextMenu.Popover>
      </ContextMenu>
      <Dropdown>
        <Button
          isIconOnly
          size="sm"
          variant="ghost"
          className={
            active
              ? undefined
              : "pointer-fine:opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 aria-expanded:opacity-100"
          }
          aria-label={"Actions for " + title}
        >
          <Ellipsis />
        </Button>
        <Dropdown.Popover placement="bottom start">
          <Dropdown.Menu aria-label="Chat actions">{items}</Dropdown.Menu>
        </Dropdown.Popover>
      </Dropdown>
    </div>
  );
}

type HistoryAction = "delete" | "fork" | "export" | "rewind" | "tag" | "rename";

export function HistoryDialog({
  item,
  kind,
  cwd,
  close,
  onFork,
  onUpdate,
  initialValue,
}: {
  item: Session;
  kind: Exclude<HistoryAction, "delete">;
  cwd: string;
  close: () => void;
  onFork: (fork: Session) => void;
  onUpdate?: (item: Session) => void;
  initialValue?: string;
}) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [path, setPath] = useState("");
  const label = {
    fork: "Fork chat",
    export: "Export Markdown",
    rewind: "Rewind in new chat",
    tag: "Tag chat",
    rename: "Rename chat",
  }[kind];
  const [value, setValue] = useState(
    initialValue ??
      (kind === "rename"
        ? labelFor(item, preferences.chats)
        : kind === "tag"
          ? (item.tag ?? "")
          : kind === "rewind"
            ? "1"
            : ""),
  );
  const invalid =
    (kind === "rewind" && !/^[1-9]\d{0,8}$/.test(value)) || (kind === "rename" && !value.trim());
  const inflight = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => inflight.current?.abort(), [cwd]);
  function dismiss() {
    inflight.current?.abort();
    close();
  }
  async function submit() {
    if (inflight.current || invalid) return;
    const controller = new AbortController();
    inflight.current = controller;
    setPending(true);
    setError("");
    const url = "/api/sessions/" + encodeURIComponent(item.id) + "/" + kind;
    try {
      if (kind === "fork" || kind === "rewind") {
        const fork = await request<Session>(
          url,
          { cwd, turns: kind === "rewind" ? Number(value) : undefined },
          15000,
          controller.signal,
        );
        if (!controller.signal.aborted) onFork(fork);
      } else if (kind === "rename" || kind === "tag") {
        const patch = await request<Partial<Session>>(url, { cwd, value }, 15000, controller.signal);
        if (controller.signal.aborted) return;
        if (kind === "rename") update(item.id, { label: undefined });
        onUpdate?.({ ...item, ...patch });
        close();
      } else {
        const result = await request<{ path: string }>(url, { cwd }, 15000, controller.signal);
        setPath(result.path);
      }
    } catch (e) {
      if (!controller.signal.aborted) setError(String(e));
    } finally {
      inflight.current = undefined;
      setPending(false);
    }
  }
  return (
    <Modal.Backdrop
      variant="blur"
      isOpen
      onOpenChange={(open) => {
        if (!open) dismiss();
      }}
    >
      <Modal.Container size="sm" placement="center">
        <Modal.Dialog>
          <Modal.Header>
            <Modal.Heading>{path ? "Chat exported" : label}</Modal.Heading>
          </Modal.Header>
          <Form
            className="min-w-0"
            onSubmit={(event) => {
              event.preventDefault();
              if (!path) void submit();
            }}
          >
            <Modal.Body className="gap-2">
              {path ? (
                <TextField value={path} isReadOnly fullWidth>
                  <Label>Saved Markdown</Label>
                  <Input onFocus={(e) => e.target.select()} />
                </TextField>
              ) : kind === "rename" || kind === "tag" || kind === "rewind" ? (
                <>
                  <TextField fullWidth value={value} onChange={setValue} isReadOnly={pending}>
                    <Label>
                      {kind === "tag" ? "Chat tag" : kind === "rename" ? "Chat name" : "User turns to omit"}
                    </Label>
                    <Input
                      autoFocus
                      maxLength={kind === "rewind" ? 9 : 120}
                      inputMode={kind === "rewind" ? "numeric" : "text"}
                    />
                  </TextField>
                  <p className="text-sm text-muted">
                    {kind === "rewind"
                      ? "Continue in a new chat without these last turns. The original chat and project files stay unchanged."
                      : kind === "tag"
                        ? "Shared with the CLI. Clear the field to remove the tag."
                        : "This name also appears in Conduit CLI history."}
                  </p>
                </>
              ) : (
                <>
                  <p className="truncate">{item.title || "Untitled chat"}</p>
                  <p className="text-sm text-muted">
                    {kind === "fork"
                      ? "Continue in a new local chat with the saved context and model. The original stays unchanged."
                      : "Save visible messages, including any pasted file text, to your private Conduit exports folder. Tool calls and hidden reasoning are excluded."}
                  </p>
                </>
              )}
              {error && <p role="alert">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button variant="ghost" type="button" onPress={dismiss}>
                {path || pending ? "Close" : "Cancel"}
              </Button>
              {path ? (
                <Button
                  onPress={() =>
                    void navigator.clipboard
                      .writeText(path)
                      .then(dismiss, () => setError("Select and copy the file path above."))
                  }
                >
                  Copy path
                </Button>
              ) : (
                <Button isPending={pending} isDisabled={invalid} type="submit">
                  {kind === "rename" || kind === "tag" ? "Save" : label}
                </Button>
              )}
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

type SearchResult = { ids: string[]; partial: boolean };
function useTranscriptSearch(cwd: string, query: string) {
  const [result, setResult] = useState<{ cwd: string; query: string; ids: Set<string>; partial: boolean }>();
  useEffect(() => {
    if (!cwd || !query) {
      setResult(undefined);
      return;
    }
    const ctl = new AbortController();
    const timer = setTimeout(() => {
      request<SearchResult>("/api/history/search", { cwd, query }, 15000, ctl.signal)
        .then(({ ids, partial }) => {
          if (!ctl.signal.aborted) setResult({ cwd, query, ids: new Set(ids), partial });
        })
        .catch(() => {
          if (!ctl.signal.aborted) setResult({ cwd, query, ids: new Set(), partial: true });
        });
    }, 300);
    return () => {
      clearTimeout(timer);
      ctl.abort();
    };
  }, [cwd, query]);
  return result?.cwd === cwd && result.query === query ? result : undefined;
}

export default function History({ chat, gate, open, onTools, onReview, extras, showChat, inPane }: Props) {
  const { setMobileOpen, mobileOverlayContainer } = useSidebar();
  const displayName = gate.displayName?.trim();
  const initials = displayName
    ?.split(/\s+/)
    .filter((_, index, parts) => index === 0 || index === parts.length - 1)
    .map((part) => Array.from(part)[0])
    .join("")
    .toLocaleUpperCase();
  const searchInput = useRef<HTMLInputElement>(null);
  const results = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (mobileOverlayContainer) searchInput.current?.focus({ preventScroll: true });
  }, [mobileOverlayContainer]);
  const { projects, chats } = useSyncExternalStore(subscribe, snapshot);
  const [search, setSearch] = useState("");
  const [removeProject, setRemoveProject] = useState(false);
  const [archive, setArchive] = useState(false);
  const cwd = chat.cwd;
  const [action, setAction] = useState<{ kind: HistoryAction; item: Session }>();
  const query = search.trim().toLowerCase();
  const found = useTranscriptSearch(cwd, query);
  useEffect(() => {
    setSearch("");
    setArchive(false);
    setAction(undefined);
    setRemoveProject(false);
    if (!cwd || preferences.projects[0] === cwd) return;
    save({ ...preferences, projects: [cwd, ...preferences.projects.filter((p) => p !== cwd)].slice(0, 8) });
  }, [cwd]);

  const matches = chat.history.filter(
    (item) =>
      !!chats[item.id]?.archived === archive &&
      (labelFor(item, chats).toLowerCase().includes(query) ||
        (item.tag && ("#" + item.tag).toLowerCase().includes(query)) ||
        found?.ids.has(item.id)),
  );
  const groups = [
    { heading: "Pinned", rows: matches.filter((item) => chats[item.id]?.pinned) },
    {
      heading: archive ? "Archived chats" : "Recent chats",
      rows: matches.filter((item) => !chats[item.id]?.pinned),
    },
  ];
  const archived = chat.history.filter((item) => chats[item.id]?.archived);
  const needsApproval = archived.some((item) => item.pending);
  const running = archived.some((item) => item.running);
  function go(action: () => void) {
    setMobileOpen(false);
    action();
  }
  function resume(item: Session) {
    if (chats[item.id]?.unread) update(item.id, { unread: false });
    go(() => {
      showChat();
      if (!inPane || item.id !== chat.session?.id) void chat.resume(item);
    });
  }
  function navigateHistory(event: React.KeyboardEvent) {
    if (
      event.nativeEvent.isComposing ||
      event.defaultPrevented ||
      event.altKey ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey
    )
      return;
    const target = event.target;
    const input = searchInput.current;
    if (!input || !(target instanceof HTMLElement)) return;
    if (target !== input && !target.hasAttribute("data-history-row")) return;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      if (target !== input) input.focus();
      else if (search) setSearch("");
      else if (archive) setArchive(false);
      else go(() => document.querySelector<HTMLElement>('[aria-label="Message Conduit"]')?.focus());
      return;
    }
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
    const rows = Array.from(results.current?.querySelectorAll<HTMLElement>("[data-history-row]") ?? []);
    if (!rows.length) return;
    const index = rows.indexOf(target);
    const next =
      event.key === "ArrowDown"
        ? rows[index + 1]
        : index < 0
          ? rows[rows.length - 1]
          : (rows[index - 1] ?? input);
    event.preventDefault();
    next?.focus();
  }
  return (
    <>
      <Sidebar.Header className="p-3 [@media(max-height:540px)]:gap-1 [@media(max-height:540px)]:py-1">
        <div className="flex items-center gap-2 px-2 py-2 text-base font-semibold tracking-tight">
          <img src="/conduit-logo.png" alt="" width="26" height="26" />
          Conduit Code
          {mobileOverlayContainer && (
            <Button
              isIconOnly
              size="sm"
              className="ml-auto"
              variant="ghost"
              aria-label="Close chat history"
              onPress={() => setMobileOpen(false)}
            >
              <Xmark />
            </Button>
          )}
        </div>
        <Button
          variant="ghost"
          size="sm"
          className="w-full justify-start"
          onPress={() =>
            go(() => {
              showChat();
              chat.newChat();
              setArchive(false);
              setSearch("");
            })
          }
        >
          <Plus /> New chat
        </Button>
        <Button variant="ghost" size="sm" className="w-full justify-start" onPress={() => go(onReview)}>
          <CodeCompare /> Review changes
        </Button>
        <Button variant="ghost" size="sm" className="w-full justify-start" onPress={() => go(onTools)}>
          <Wrench /> Tools
        </Button>
        {extras}
        <SearchField
          className="my-2"
          aria-label={archive ? "Search archived chats" : "Search chats"}
          fullWidth
          value={search}
          onChange={setSearch}
          onSubmit={() => {
            const first = groups[0].rows[0] || groups[1].rows[0];
            if (first) resume(first);
          }}
        >
          <SearchField.Group>
            <SearchField.SearchIcon />
            <SearchField.Input
              ref={searchInput}
              data-history-search=""
              onKeyDownCapture={navigateHistory}
              placeholder={archive ? "Search archive" : "Search chats"}
              className="w-full min-w-0"
            />
            <SearchField.ClearButton aria-label="Clear search" />
          </SearchField.Group>
        </SearchField>
        <Dropdown>
          <Button variant="ghost" size="sm" className="w-full justify-start" aria-label="Recent projects">
            <Folder />
            <span className="min-w-0 flex-1 truncate text-left" title={cwd}>
              {cwd ? projectName(cwd) : "Projects"}
            </span>
            <ChevronDown />
          </Button>
          <Dropdown.Popover placement="bottom start" className="w-80 max-w-[calc(100vw-2rem)]">
            <Dropdown.Menu aria-label="Recent projects">
              <Dropdown.Item
                id="choose"
                textValue="Open project"
                onAction={() => go(() => void chat.chooseFolder())}
              >
                <FolderOpen />
                <Label>Open project…</Label>
              </Dropdown.Item>
              {projects.map((path) => (
                <Dropdown.Item
                  key={path}
                  id={path}
                  textValue={path}
                  onAction={() => {
                    if (path !== cwd) go(() => void chat.switchFolder(path));
                  }}
                >
                  <Folder />
                  <Label className="min-w-0">
                    <span className="block truncate">
                      {projectName(path)}
                      {path === cwd ? " · Current" : ""}
                    </span>
                    <span className="block text-xs [overflow-wrap:anywhere]">{path}</span>
                  </Label>
                </Dropdown.Item>
              ))}
              {cwd && (
                <Dropdown.Item
                  id="remove"
                  textValue="Remove project"
                  variant="danger"
                  onAction={() => setRemoveProject(true)}
                >
                  <TrashBin />
                  <Label>Remove project…</Label>
                </Dropdown.Item>
              )}
            </Dropdown.Menu>
          </Dropdown.Popover>
        </Dropdown>
      </Sidebar.Header>
      <Sidebar.Content className="px-3" ref={results} onKeyDownCapture={navigateHistory}>
        {query && found && matches.length > 0 && (
          <p role="status" className="px-2 py-2 text-sm">
            {matches.length} matching {matches.length === 1 ? "chat" : "chats"}
          </p>
        )}
        {groups.map(
          ({ heading, rows }) =>
            rows.length > 0 && (
              <section key={heading} aria-label={heading}>
                <h2 className="px-2 py-2 text-xs font-medium">{heading}</h2>
                {rows.map((item) => (
                  <ChatRow
                    chat={chat}
                    key={item.id}
                    item={item}
                    custom={chats[item.id] || {}}
                    active={!inPane && item.id === chat.session?.id}
                    resume={() => resume(item)}
                    action={(kind) => setAction({ kind, item })}
                  />
                ))}
              </section>
            ),
        )}
        {query && !found && (
          <p role="status" className="px-2 py-2 text-sm">
            Searching messages…
          </p>
        )}
        {found?.partial && (
          <p role="status" className="px-2 py-2 text-sm">
            Some messages could not be searched.
          </p>
        )}
        {!matches.length && (!query || (found && !found.partial)) && (
          <p className="px-2 py-2 text-sm" role="status">
            {chat.phase === "loading"
              ? "Loading chats…"
              : query
                ? "No matching chats"
                : archive
                  ? "No archived chats"
                  : "No chats in this folder yet"}
          </p>
        )}
      </Sidebar.Content>
      <Sidebar.Footer className="p-3 [@media(max-height:540px)]:gap-1 [@media(max-height:540px)]:py-1">
        <Button
          variant="ghost"
          className="w-full justify-start"
          size="sm"
          onPress={() => {
            setArchive(!archive);
            setSearch("");
          }}
        >
          {archive ? (
            <Comment />
          ) : needsApproval ? (
            <ShieldCheck aria-label="Needs approval" />
          ) : running ? (
            <Spinner size="sm" aria-label="In progress" />
          ) : (
            <Archive />
          )}
          {archive ? "Back to chats" : "Archived chats"}
          {!archive && archived.length > 0 && <span className="ms-auto">{archived.length}</span>}
        </Button>
        <Dropdown>
          <Button
            variant="ghost"
            className="w-full justify-start gap-2 px-2"
            aria-label="Profile and settings"
            aria-description={displayName}
          >
            <Avatar size="sm" color="accent" variant="soft" aria-hidden>
              <Avatar.Fallback>{initials || <Person />}</Avatar.Fallback>
            </Avatar>
            <span className="min-w-0 flex-1 truncate text-start font-normal" title={displayName}>
              {displayName || "Settings"}
            </span>
            <ChevronDown aria-hidden />
          </Button>
          <Dropdown.Popover placement="top start">
            <Dropdown.Menu aria-label="Profile and settings">
              {(
                [
                  ["account", "Account", Person],
                  ["providers", "Providers", LayoutSideContentLeft],
                  ["roles", "Model roles", Sliders],
                  ["appearance", "Settings", Gear],
                ] as const
              ).map(([id, name, Icon]) => (
                <Dropdown.Item id={id} key={id} textValue={name} onAction={() => go(() => open(id))}>
                  <Icon />
                  <Label>{name}</Label>
                </Dropdown.Item>
              ))}
            </Dropdown.Menu>
          </Dropdown.Popover>
        </Dropdown>
      </Sidebar.Footer>
      {removeProject && <DeleteDialog chat={chat} close={() => setRemoveProject(false)} />}
      {action?.kind === "delete" ? (
        <DeleteDialog chat={chat} item={action.item} close={() => setAction(undefined)} />
      ) : (
        action && (
          <HistoryDialog
            item={action.item}
            kind={action.kind}
            onUpdate={chat.updateHistory}
            cwd={cwd}
            close={() => setAction(undefined)}
            onFork={(fork) => {
              setAction(undefined);
              setSearch("");
              setArchive(false);
              chat.addHistory(fork);
              resume(fork);
            }}
          />
        )
      )}
    </>
  );
}
