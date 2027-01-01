import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import { Reveal, attachmentKey } from "./workspaceMotion";
import { GitAction, WorkspaceConsole } from "./Workspace";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { Disclosure, Button, Drawer, ScrollShadow, SearchField, Tooltip, Chip } from "@heroui/react";
import { lazy, Suspense } from "react";
import { Loader } from "@heroui-pro/react";
import { WorkspaceTabs, views, type ContextTab } from "./WorkspaceTabs";
import Simulator from "./Simulator";
import Browser from "./Browser";
const InteractiveTerminal = lazy(() => import("./InteractiveTerminal"));
import ToolPanel from "./ToolPanel";
import ProjectFiles from "./ProjectFiles";
import {
  ChevronRight,
  FileText,
  FolderOpen,
  FileCode,
  CodeFork,
  Paperclip,
  Plus,
  ArrowsExpand,
  LayoutSideContentRight,
  ArrowsRotateRight,
  Xmark,
} from "@gravity-ui/icons";
import { request } from "./api";
import DiffViewer from "./DiffViewer";
import type { Message, Usage } from "./useChat";
import TaskActivity from "./TaskActivity";
import { callStatus } from "./taskHistory";

interface Attachment {
  name: string;
  size: number;
}

export type { ContextTab } from "./WorkspaceTabs";
interface ContextProps {
  onWorkspace?: (cwd: string) => void;
  usage?: Usage;
  tab: ContextTab;
  onSelect: (v: ContextTab) => void;
  onFile: (file: File) => void;
  onComment: (text: string) => void;
  overlay: boolean;
  open: boolean;
  onClose: () => void;
  cwd: string;
  model: string;
  sessionId?: string;
  messages: Message[];
  files: Attachment[];
  onAdd: () => void;
  onRemove: (i: number) => void;
}

interface GitStatus {
  head?: string;
  repository: boolean;
  branch: string;
  upstream?: string;
  changes: { path: string; status: string }[];
  total: number;
}

function Files({ items, remove }: { items: Attachment[]; remove?: ContextProps["onRemove"] }) {
  return (
    <ul>
      <AnimatePresence initial={false}>
        {items.map((file, i) => {
          const { name, size } = file;
          return (
            <Reveal row key={attachmentKey(file)} className="flex items-center gap-2">
              <div className="flex w-full min-h-9 items-center gap-2">
                <FileText aria-hidden />
                <span className="flex-1 truncate" title={name}>
                  {name}
                </span>
                <small className="text-xs">
                  {size < 1024 ? size + " B" : Math.ceil(size / 1024) + " KB"}
                </small>
                {remove && (
                  <Button
                    isIconOnly
                    size="sm"
                    variant="ghost"
                    aria-label={"Remove " + name}
                    onPress={() => remove(i)}
                  >
                    <Xmark aria-hidden />
                  </Button>
                )}
              </div>
            </Reveal>
          );
        })}
      </AnimatePresence>
    </ul>
  );
}

const gitLabels: Record<string, string> = {
  A: "Added",
  M: "Modified",
  R: "Renamed",
  C: "Copied",
  D: "Deleted",
  U: "Conflict",
  T: "Type changed",
  "?": "Untracked",
};

function Changes({
  onWorkspace,
  cwd,
  refreshKey,
  open,
  onComment,
}: {
  onComment: (text: string) => void;
  cwd: string;
  onWorkspace?: ContextProps["onWorkspace"];
  refreshKey: string;
  open: boolean;
}) {
  const [query, setQuery] = useState("");
  const [tree, setTree] = useState("");
  const [git, setGit] = useState<GitStatus>();
  const [selected, setSelected] = useState<string>();
  const [revision, setRevision] = useState(0);
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  useEffect(() => {
    setSelected(undefined);
    setGit(undefined);
    setError("");
  }, [cwd]);
  useEffect(() => {
    if (!open || !cwd) return;
    let active = true;
    setPending(true);
    setError("");
    request<GitStatus>("/api/context?cwd=" + encodeURIComponent(cwd))
      .then((result) => {
        if (active) setGit(result);
      })
      .catch((e) => {
        if (active) setError(e instanceof Error ? e.message : String(e));
      })
      .finally(() => {
        if (active) setPending(false);
      });
    return () => {
      active = false;
    };
  }, [cwd, refreshKey, open, revision]);
  const matches =
    git?.changes.filter(({ path }) => path.toLowerCase().includes(query.trim().toLowerCase())) ?? [];
  return (
    <section aria-label="Git changes" className="py-3">
      <header className="mb-2 flex items-center justify-between">
        <h3 className="font-medium">Changes</h3>
        <Button
          isIconOnly
          variant="ghost"
          size="sm"
          aria-label="Refresh Git status"
          isDisabled={pending || !cwd}
          onPress={() => setRevision((n) => n + 1)}
        >
          <ArrowsRotateRight aria-hidden className={pending ? "motion-safe:animate-spin" : undefined} />
        </Button>
      </header>
      {error ? (
        <p role="status" className="wrap-anywhere">
          {error}
        </p>
      ) : !cwd ? (
        <p>Choose a project folder</p>
      ) : !git ? (
        <p role="status">Reading Git status…</p>
      ) : !git.repository ? (
        <p>No Git repository in this folder</p>
      ) : (
        <>
          <Disclosure defaultExpanded>
            <Disclosure.Heading>
              <Disclosure.Trigger
                className="flex min-h-9 w-full items-center gap-2 text-start"
                aria-label={"Changed files on " + git.branch + ", " + git.total}
              >
                <CodeFork aria-hidden />
                <span
                  className="min-w-0 flex-1 truncate"
                  title={git.upstream ? git.branch + " → " + git.upstream : git.branch}
                >
                  {git.branch || "Detached HEAD"}
                </span>
                <Chip size="sm" variant="soft">
                  {git.total} {git.total === 1 ? "file" : "files"}
                </Chip>
                <Disclosure.Indicator />
              </Disclosure.Trigger>
            </Disclosure.Heading>
            <Disclosure.Content>
              <Disclosure.Body className="space-y-2 p-0 pt-2">
                {!git.total && <p>Working tree clean</p>}
                {(git.changes.length > 6 || query) && (
                  <SearchField aria-label="Filter changed files" fullWidth value={query} onChange={setQuery}>
                    <SearchField.Group>
                      <SearchField.SearchIcon />
                      <SearchField.Input className="min-w-0 w-full" placeholder="Filter changed files" />
                      <SearchField.ClearButton aria-label="Clear file filter" />
                    </SearchField.Group>
                  </SearchField>
                )}
                {!!git.total && !matches.length && <p role="status">No matching changes</p>}
                <ul className="max-h-[30dvh] overflow-y-auto">
                  {matches.map(({ path, status }) => (
                    <li key={path}>
                      <Button
                        className="w-full min-w-0 justify-start text-start"
                        variant="ghost"
                        size="sm"
                        onPress={() => setSelected(path)}
                        aria-label={"View diff for " + path + ", " + (gitLabels[status] || status)}
                      >
                        <FileCode aria-hidden />
                        <span className="flex-1 truncate" title={path} dir="auto">
                          {path}
                        </span>
                        <Chip
                          size="sm"
                          variant="soft"
                          color={status === "D" ? "danger" : status === "A" ? "success" : "default"}
                        >
                          {gitLabels[status] || status}
                        </Chip>
                      </Button>
                    </li>
                  ))}
                </ul>
                {git.total > git.changes.length && <p>Showing the first {git.changes.length} files</p>}
                {git.head && (
                  <div className="my-1 flex flex-wrap items-center gap-2">
                    <GitAction
                      label="New detached worktree"
                      options={{ cwd, action: "worktree", expected: git.head }}
                      complete={setTree}
                    />
                    {tree && (
                      <>
                        <span role="status" className="text-xs wrap-anywhere">
                          {tree}
                        </span>
                        {onWorkspace && (
                          <Button size="sm" onPress={() => onWorkspace(tree)}>
                            Open worktree
                          </Button>
                        )}
                      </>
                    )}
                  </div>
                )}
              </Disclosure.Body>
            </Disclosure.Content>
          </Disclosure>
          <DiffViewer
            onChange={() => setRevision((n) => n + 1)}
            cwd={cwd}
            paths={git.changes.map((file) => file.path)}
            path={open ? selected : undefined}
            onComment={onComment}
            select={setSelected}
          />
        </>
      )}
    </section>
  );
}

export default function ContextPanel({
  onWorkspace,
  usage,
  tab,
  onSelect,
  onFile,
  onComment,
  open,
  onClose,
  overlay,
  cwd,
  model,
  sessionId,
  messages,
  files,
  onAdd,
  onRemove,
}: ContextProps) {
  const [opened, setOpened] = useState<ContextTab[]>([]);
  const reduced = useReducedMotion();
  const native = tab === "terminal" || tab === "browser" || tab === "simulator";
  useEffect(() => {
    if (native && open) setOpened((ids) => (ids.includes(tab) ? ids : [...ids, tab]));
  }, [tab, native, open]);
  const panel = useRef<HTMLDivElement>(null);
  const [expanded, setExpanded] = useState(false);
  const expandButton = useRef<HTMLButtonElement>(null);
  const expandLabel = expanded ? "Restore workspace" : "Expand workspace";
  useLayoutEffect(() => {
    if (!open) setExpanded(false);
    if (!open || !expanded || overlay) return;
    // Keep AppLayout's measured widths and native sessions intact underneath.
    const pane = panel.current?.closest("#app-layout-aside");
    const siblings = Array.from(pane?.parentElement?.children ?? []).filter(
      (el): el is HTMLElement => el instanceof HTMLElement && el !== pane && !el.inert,
    );
    // The glass sidebar paints over the aside in WKWebView even when inert.
    // Hide its paint while preserving the layout measurements for restore.
    const visibility = siblings.map((el) => el.style.visibility);
    for (const el of siblings) {
      el.inert = true;
      el.style.visibility = "hidden";
    }
    return () => {
      siblings.forEach((el, index) => {
        el.inert = false;
        el.style.visibility = visibility[index];
      });
    };
  }, [open, expanded, overlay]);
  useLayoutEffect(() => {
    if (!reduced && open) panel.current?.animate([{ opacity: 0.65 }, { opacity: 1 }], { duration: 160 });
  }, [expanded, reduced, open]);
  function restore() {
    setExpanded(false);
    expandButton.current?.focus();
  }
  const [connectServer, setConnectServer] = useState(false);
  useEffect(() => {
    // Only the first Tools mount after the Summary shortcut should open the form.
    if (tab === "tools") setConnectServer(false);
  }, [tab]);
  function close() {
    if (!overlay && panel.current?.contains(document.activeElement)) {
      requestAnimationFrame(() =>
        document.querySelector<HTMLElement>('[aria-controls="context-panel"]')?.focus(),
      );
    }
    onClose();
  }
  useEffect(() => {
    if (!open || overlay) return;
    function escape(event: KeyboardEvent) {
      if (
        event.key !== "Escape" ||
        (event.target instanceof Element && !!event.target.closest("[data-terminal]")) ||
        event.defaultPrevented ||
        event.isComposing ||
        (!expanded && !panel.current?.contains(document.activeElement)) ||
        document.querySelector('[role="dialog"],[role="menu"],[role="listbox"]')
      )
        return;
      event.preventDefault();
      if (expanded) restore();
      else close();
    }
    window.addEventListener("keydown", escape);
    return () => window.removeEventListener("keydown", escape);
  });
  const sent = messages.flatMap((row) => row.attachments ?? []);
  const tools = messages.flatMap((row) => row.toolCalls ?? []);
  const completed = tools.filter((tool) => !tool.pending);
  const refreshKey = (sessionId || "") + ":" + (completed[completed.length - 1]?.id || "");
  const body = (
    <div
      ref={panel}
      className={`flex h-full min-h-0 flex-col gap-2 text-sm w-full min-w-0 ${expanded && !overlay ? "fixed inset-0 z-10 bg-background" : ""}`}
      id="context-panel"
    >
      <header className="flex items-center justify-between px-4 pt-4">
        <h2 className="flex-1 text-base font-semibold">{native ? views[tab][0] : "Context"}</h2>
        <Tooltip>
          <Button
            ref={expandButton}
            isIconOnly
            variant="ghost"
            size="sm"
            onPress={() => setExpanded(!expanded)}
            aria-label={expandLabel}
          >
            {expanded ? <LayoutSideContentRight aria-hidden /> : <ArrowsExpand aria-hidden />}
          </Button>
          <Tooltip.Content>{expandLabel}</Tooltip.Content>
        </Tooltip>
        <Button isIconOnly variant="ghost" size="sm" onPress={close} aria-label="Close context">
          <Xmark aria-hidden />
        </Button>
      </header>
      <WorkspaceTabs
        tab={tab}
        opened={opened}
        select={onSelect}
        close={() => {
          setOpened((ids) => ids.filter((id) => id !== tab));
          onSelect("summary");
        }}
      />
      {opened.map((id) => {
        const active = open && tab === id;
        return (
          <motion.div
            initial={reduced ? false : { opacity: 0 }}
            animate={{ opacity: active ? 1 : 0 }}
            transition={{ duration: reduced ? 0 : 0.14 }}
            key={id}
            className={active ? "flex min-h-0 min-w-0 flex-1 flex-col overflow-auto px-3 pb-3" : "hidden"}
          >
            {id === "terminal" ? (
              <Suspense fallback={<Loader label="Loading terminal" />}>
                <InteractiveTerminal cwd={cwd} active={active} />
              </Suspense>
            ) : id === "browser" ? (
              <Browser active={active} />
            ) : (
              <Simulator active={active} />
            )}
          </motion.div>
        );
      })}
      {!native && (
        <motion.div
          key={tab}
          className="flex min-h-0 flex-1 flex-col"
          initial={reduced ? false : { opacity: 0, y: 4 }}
          animate={{ opacity: 1, y: 0 }}
          transition={{ duration: 0.14 }}
        >
          <ScrollShadow
            key={tab}
            tabIndex={0}
            className="min-h-0 flex-1 divide-y divide-separator overscroll-contain px-4 pb-4"
            role="region"
            aria-label={
              tab === "files" ? "Project files" : tab === "tools" ? "Tools and extensions" : views[tab][0]
            }
          >
            {tab === "summary" && (
              <>
                {open && <TaskActivity key={sessionId} sessionId={sessionId} messages={messages} />}
                <Changes
                  key={cwd}
                  onWorkspace={onWorkspace}
                  onComment={(text) => {
                    onComment(text);
                    if (overlay) close();
                    else setExpanded(false);
                  }}
                  open={open}
                  cwd={cwd}
                  refreshKey={refreshKey}
                />
                {cwd && (
                  <WorkspaceConsole
                    key={"terminal" + cwd}
                    cwd={cwd}
                    openTerminal={() => onSelect("terminal")}
                  />
                )}
                <section aria-label="Attachments" className="py-3">
                  <header className="mb-2 flex items-center justify-between">
                    <h3 className="font-medium">Sources</h3>
                    <div className="flex items-center gap-1">
                      <Tooltip>
                        <Button
                          size="sm"
                          variant="secondary"
                          isIconOnly
                          aria-label="Browse project files"
                          onPress={() => onSelect("files")}
                        >
                          <FolderOpen aria-hidden />
                        </Button>
                        <Tooltip.Content>Browse project files</Tooltip.Content>
                      </Tooltip>
                      <Tooltip>
                        <Button
                          variant="secondary"
                          isIconOnly
                          size="sm"
                          aria-label="Attach files"
                          onPress={onAdd}
                        >
                          <Plus aria-hidden />
                        </Button>
                        <Tooltip.Content>Attach files</Tooltip.Content>
                      </Tooltip>
                    </div>
                  </header>
                  {!files.length && !sent.length && (
                    <Button size="sm" className="w-full justify-start" variant="secondary" onPress={onAdd}>
                      <Paperclip aria-hidden /> Add files to chat
                    </Button>
                  )}
                  <AnimatePresence initial={false}>
                    {!!files.length && (
                      <Reveal>
                        <p>Next message</p>
                        <Files items={files} remove={onRemove} />
                      </Reveal>
                    )}
                  </AnimatePresence>
                  {!!sent.length && (
                    <>
                      <p className="mt-2 text-xs">Sent in chat · {sent.length}</p>
                      <Files items={sent.slice(-3).reverse()} />
                      {sent.length > 3 && (
                        <Disclosure>
                          <Disclosure.Heading>
                            <Disclosure.Trigger className="flex min-h-9 w-full items-center gap-2">
                              Earlier files · {sent.length - 3}
                              <Disclosure.Indicator />
                            </Disclosure.Trigger>
                          </Disclosure.Heading>
                          <Disclosure.Content>
                            <Disclosure.Body className="p-0">
                              <Files items={sent.slice(0, -3).reverse()} />
                            </Disclosure.Body>
                          </Disclosure.Content>
                        </Disclosure>
                      )}
                    </>
                  )}
                </section>
                <section aria-label="Extensions" className="py-3">
                  <header className="mb-2 flex items-center justify-between gap-2">
                    <h3 className="font-medium">Tools &amp; extensions</h3>
                    <Button size="sm" variant="secondary" onPress={() => onSelect("tools")}>
                      Manage <ChevronRight aria-hidden />
                    </Button>
                  </header>
                  <Button
                    size="sm"
                    className="w-full justify-start"
                    variant="secondary"
                    isDisabled={!cwd}
                    onPress={() => {
                      setConnectServer(true);
                      onSelect("tools");
                    }}
                  >
                    <Plus aria-hidden /> Connect an MCP server
                  </Button>
                </section>
                <section aria-label="Conversation details" className="py-3">
                  <h3 className="mb-2 font-medium">Conversation</h3>
                  <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-3 py-2 wrap-anywhere">
                    <dt>Project</dt>
                    <dd className="text-end" title={cwd}>
                      {cwd.split(/[\\/]/).filter(Boolean).pop() || cwd || "—"}
                    </dd>
                    <dt>Model</dt>
                    <dd className="text-end" title={model}>
                      {model || "Default"}
                    </dd>
                    <dt>Messages</dt>
                    <dd className="text-end">{messages.length}</dd>
                    {usage && (
                      <>
                        <dt>Last input</dt>
                        <dd className="text-end">
                          {(
                            usage.input_tokens +
                            (usage.cache_read_input_tokens ?? 0) +
                            (usage.cache_creation_input_tokens ?? 0)
                          ).toLocaleString()}{" "}
                          tokens
                        </dd>
                        <dt>Last output</dt>
                        <dd className="text-end">{usage.output_tokens.toLocaleString()} tokens</dd>
                        {!!usage.cache_read_input_tokens && (
                          <>
                            <dt>Cache read</dt>
                            <dd className="text-end">
                              {usage.cache_read_input_tokens.toLocaleString()} tokens
                            </dd>
                          </>
                        )}
                      </>
                    )}
                    {sessionId && (
                      <>
                        <dt>Session</dt>
                        <dd className="text-end" title={sessionId}>
                          {sessionId.slice(0, 8)}
                        </dd>
                      </>
                    )}
                  </dl>
                  {!!tools.length && (
                    <Disclosure>
                      <Disclosure.Heading>
                        <Disclosure.Trigger className="flex min-h-9 w-full items-center gap-2">
                          Tool calls · {tools.length}
                          <Disclosure.Indicator />
                        </Disclosure.Trigger>
                      </Disclosure.Heading>
                      <Disclosure.Content>
                        <Disclosure.Body className="p-0">
                          <ul>
                            {tools.map((t) => (
                              <li key={t.id} className="flex min-h-9 items-center gap-2">
                                <span className="flex-1 truncate" title={t.name}>
                                  {t.name}
                                </span>
                                <small className="text-xs capitalize">{callStatus(t)}</small>
                              </li>
                            ))}
                          </ul>
                        </Disclosure.Body>
                      </Disclosure.Content>
                    </Disclosure>
                  )}
                </section>
              </>
            )}
            {tab === "files" && open && (
              <ProjectFiles
                key={cwd}
                cwd={cwd}
                attach={(file) => {
                  onFile(file);
                  if (overlay) close();
                  else {
                    setExpanded(false);
                    onSelect("summary");
                  }
                }}
              />
            )}
            {tab === "tools" && open && <ToolPanel key={cwd} cwd={cwd} startAdding={connectServer} />}
          </ScrollShadow>
        </motion.div>
      )}
    </div>
  );
  if (overlay)
    return (
      <Drawer.Backdrop
        variant="blur"
        isOpen={open}
        onOpenChange={(next) => {
          if (next) return;
          if (expanded) restore();
          else onClose();
        }}
        isDismissable
      >
        <Drawer.Content placement="right">
          <Drawer.Dialog className={expanded ? "p-0 w-screen max-w-none" : "p-0"} aria-label="Context">
            {body}
          </Drawer.Dialog>
        </Drawer.Content>
      </Drawer.Backdrop>
    );
  return (
    <div
      role="region"
      aria-label="Context"
      className="h-full min-w-0 overflow-hidden"
      data-open={open}
      inert={!open}
    >
      {body}
    </div>
  );
}
