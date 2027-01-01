import { imageURL } from "./attachments";
import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import { Reveal, attachmentKey } from "./workspaceMotion";
import { useWorkspaceLayout } from "./useWorkspaceLayout";
import { useSlashCommands } from "./SlashCommands";
import Schedule from "./Schedule";
import QueuePanel from "./QueuePanel";
import { DecisionCard } from "./DecisionCard";
import RunStatus from "./RunStatus";
import { useEffect, useRef, useState } from "react";
import { Heading } from "react-aria-components";
import { Alert, Disclosure, Button, Spinner, ToggleButton } from "@heroui/react";
import {
  AppLayout,
  ApprovalCard,
  ChatAttachment,
  ChatConversation,
  ChatMessage,
  DropZone,
  PromptInput,
  Sidebar,
  ChatMessageActions,
} from "@heroui-pro/react";
import {
  ChevronLeft,
  ChevronRight,
  FolderOpen,
  Sliders,
  Magnifier,
  Pencil,
  Files,
  CodeCompare,
  Wrench,
  ListCheck,
  Gear,
  LayoutSideContentRight,
  Paperclip,
  Sparkles,
  Square,
  CommentPlus,
  FileText,
  Xmark,
} from "@gravity-ui/icons";
import Space, { Destinations, usePaneEscape, type Pane } from "./Space";
import CodeReview from "./CodeReview";
import TurnBar from "./TurnBar";
import History, { ChatMenu, useChatLabel } from "./History";
import { QuickActions } from "./QuickActions";
import { ChatTool } from "@heroui-pro/react/chat-tool";
import { Markdown } from "@heroui-pro/react/markdown";
import type { SetupGate } from "./types";
import { useChat, type Message } from "./useChat";
import { useRecall, Suggestions } from "./ComposerTools";
import ContextPanel, { type ContextTab } from "./ContextPanel";
import { Settings, type Page } from "./Settings";
import { ModelPicker } from "./ModelPicker";

interface Props {
  gate: SetupGate;
  dark: boolean;
  toggleTheme: () => void;
  onRefresh: () => void;
  size: string;
  setSize: (v: string) => void;
}

function TranscriptRow({
  row,
  reuse,
  report,
}: {
  row: Message;
  reuse: (s: string) => void;
  report: (s: string) => void;
}) {
  const [copied, setCopied] = useState("");
  const actions = row.content && (
    <ChatMessageActions>
      <ChatMessageActions.Copy
        aria-label="Copy message"
        isCopied={copied === row.content}
        onPress={async () => {
          try {
            await navigator.clipboard.writeText(row.content);
            setCopied(row.content);
            setTimeout(() => setCopied(""), 1800);
          } catch {
            report("Copy failed. Select the message and copy it with your keyboard.");
          }
        }}
      />
      {row.role === "user" && (
        <ChatMessage.Action aria-label="Reuse prompt" onPress={() => reuse(row.content)}>
          <Pencil />
        </ChatMessage.Action>
      )}
    </ChatMessageActions>
  );
  if (row.role === "user") {
    return (
      <ChatMessage.User data-chat-turn="" id={"turn-" + row.id} tabIndex={-1}>
        <ChatMessage.Bubble>
          <ChatMessage.Content className="whitespace-pre-wrap [overflow-wrap:anywhere]">
            {row.content}
            {row.attachments?.map((f, i) => (
              <Disclosure key={i} className="mt-2">
                <Disclosure.Heading>
                  <Disclosure.Trigger className="flex items-center gap-2">
                    <FileText />
                    {f.name}
                  </Disclosure.Trigger>
                </Disclosure.Heading>
                <Disclosure.Content>
                  <Disclosure.Body className="p-0">
                    {imageURL(f) ? <img className="max-h-48 object-contain" src={imageURL(f)} alt={f.name} /> : f.data ? <span>PDF · {f.size.toLocaleString()} bytes</span> : <pre className="max-h-48 overflow-auto whitespace-pre-wrap">{f.text}</pre>}
                  </Disclosure.Body>
                </Disclosure.Content>
              </Disclosure>
            ))}
          </ChatMessage.Content>
        </ChatMessage.Bubble>
        {actions}
      </ChatMessage.User>
    );
  }
  return (
    <ChatMessage.Assistant>
      <ChatMessage.Avatar alt="Conduit" src="/conduit-logo.png" fallback="C" />
      <ChatMessage.Body className="min-w-0">
        {row.content && (
          <ChatMessage.Content className="min-w-0 [overflow-wrap:anywhere]">
            <Markdown
              components={{
                img: ({ alt }) => <span>{alt}</span>,
                a: ({ children, href }) => (
                  <span className="underline" title={href}>
                    {children}
                    {href && " (" + href + ")"}
                  </span>
                ),
              }}
            >
              {row.content}
            </Markdown>
          </ChatMessage.Content>
        )}
        {row.toolCalls?.map((tool) => (
          <ChatTool
            key={tool.id}
            toolCallId={tool.id}
            toolName={tool.name}
            input={tool.input}
            output={tool.output}
            errorText={tool.isError ? tool.output : undefined}
            state={tool.pending ? "input-available" : tool.isError ? "output-error" : "output-available"}
          />
        ))}
        {actions}
      </ChatMessage.Body>
    </ChatMessage.Assistant>
  );
}

export default function MainScreen(props: Props) {
  const { gate } = props;
  const { historyOpen, setHistoryOpen, contextOpen, setContextOpen, overlay, layout } = useWorkspaceLayout();
  const [tab, setTab] = useState<ContextTab>("summary");
  function showPanel(view: ContextTab) {
    setTab(view);
    setContextOpen(true);
  }
  const fileInput = useRef<HTMLInputElement>(null);
  function pickFiles() {
    setPane(undefined);
    fileInput.current?.click();
  }

  const [page, setPage] = useState<Page>();
  const restore = useRef<HTMLElement | null>(null);
  const [runtimeTab, setRuntimeTab] = useState<string>();
  function open(p: Page, tab?: string) {
    setRuntimeTab(tab);
    restore.current = document.activeElement as HTMLElement;
    setPage(p);
  }
  function close() {
    setPage(undefined);
    requestAnimationFrame(() => {
      const prev = restore.current;
      if (prev?.isConnected && prev !== document.body) prev.focus();
      else document.querySelector<HTMLElement>('[aria-label="Message Conduit"]')?.focus();
    });
  }
  const chat = useChat();
  const { phase, session, approval, cwd } = chat;
  const sessionLabel = useChatLabel(session);
  const [commands, setCommands] = useState(false);
  function searchHistory() {
    if (matchMedia("(width < 48rem)").matches) {
      document.querySelector<HTMLElement>('[aria-label="Open chat history"]')?.click();
      return;
    }
    setHistoryOpen(true);
    requestAnimationFrame(() =>
      document.querySelector<HTMLInputElement>("input[data-history-search]")?.focus(),
    );
  }
  const slash = useSlashCommands(chat, open, showPanel, commands, setCommands, searchHistory);
  const [dropping, setDropping] = useState(false);
  useEffect(() => {
    // Prevent a file dropped outside the composer from replacing the webview.
    function guard(event: DragEvent) {
      if (event.dataTransfer?.types.includes("Files")) event.preventDefault();
      if (event.type !== "dragover") setDropping(false);
    }
    window.addEventListener("dragover", guard);
    window.addEventListener("drop", guard);
    window.addEventListener("dragend", guard);
    return () => {
      window.removeEventListener("dragover", guard);
      window.removeEventListener("drop", guard);
      window.removeEventListener("dragend", guard);
    };
  }, []);
  function reuse(text: string) {
    setPane(undefined);
    chat.setDraft((previous) => (previous ? previous + "\n" + text : text));
    requestAnimationFrame(() =>
      document.querySelector<HTMLElement>('[aria-label="Message Conduit"]')?.focus(),
    );
  }
  const folder = cwd.split(/[\\/]/).filter(Boolean).pop() || cwd;
  const recall = useRecall(chat);
  const [suggest, setSuggest] = useState(false);
  function closeSuggestion() {
    setSuggest(false);
    document.querySelector<HTMLElement>('[aria-label="Message Conduit"]')?.focus();
  }
  const [pane, setPane] = useState<Pane>();
  const [nero, setNero] = useState(false);
  const reduced = useReducedMotion();
  useEffect(() => setSuggest(false), [session?.id, cwd, page, pane]);
  function showChat() {
    setPane(undefined);
    requestAnimationFrame(() =>
      document.querySelector<HTMLElement>('[aria-label="Message Conduit"]')?.focus(),
    );
  }
  function navigate(direction: "back" | "forward") {
    if (!pane || direction === "forward") chat.navigate(direction);
    showChat();
  }
  function newChat() {
    showChat();
    chat.newChat();
  }
  usePaneEscape(pane === "review", showChat);
  const menu = (
    <History
      showChat={showChat}
      inPane={!!pane}
      extras={
        <Destinations
          active={pane}
          open={(id) => (id === "nero" ? setNero(true) : setPane(id))}
          show={showPanel}
        />
      }
      onReview={() => showPanel("summary")}
      onTools={() => showPanel("tools")}
      chat={chat}
      gate={gate}
      open={open}
    />
  );
  const running = phase === "running" || phase === "stopping";
  useEffect(() => {
    function key(e: KeyboardEvent) {
      if (e.target instanceof Element && e.target.closest("[data-terminal]")) return;
      if (commands && e.key === "Escape" && !e.isComposing) {
        e.preventDefault();
        e.stopPropagation();
        setCommands(false);
        requestAnimationFrame(() =>
          document.querySelector<HTMLElement>('[aria-label="Message Conduit"]')?.focus(),
        );
        return;
      }
      if (
        e.key === "Escape" &&
        suggest &&
        !page &&
        !e.defaultPrevented &&
        !e.isComposing &&
        !document.querySelector('[role="dialog"],[role="menu"],[role="listbox"]')
      ) {
        e.preventDefault();
        closeSuggestion();
        return;
      }
      if (
        e.defaultPrevented ||
        e.isComposing ||
        page ||
        !(e.ctrlKey || e.metaKey) ||
        document.querySelector('[role="dialog"]:not([data-exiting] *)')
      )
        return;
      const k = e.key.toLowerCase();
      if (k === "[" || k === "]") {
        e.preventDefault();
        navigate(k === "[" ? "back" : "forward");
      }
      if (k === "k") {
        e.preventDefault();
        setCommands(true);
      }
      if (k === "e" && e.shiftKey) {
        e.preventDefault();
        showPanel("files");
      }
      if (e.code === "Backquote" && e.ctrlKey && !e.shiftKey && !e.altKey) {
        e.preventDefault();
        showPanel("terminal");
      }
      if (k === "b" && e.shiftKey) {
        e.preventDefault();
        setContextOpen((v) => !v);
      }
      if (k === ",") {
        e.preventDefault();
        open("account");
      }
      if (k === "m" && e.shiftKey) {
        e.preventDefault();
        open("roles");
      }
      if (k === "n") {
        e.preventDefault();
        newChat();
      }
    }
    window.addEventListener("keydown", key, true);
    return () => window.removeEventListener("keydown", key, true);
  }, [chat, page, suggest, commands, pane]);
  return (
    <>
      {slash.dialog}
      <QuickActions
        open={commands}
        setOpen={setCommands}
        actions={{
          "New chat": newChat,
          ...(pane || chat.canGoBack ? { "Go back": () => navigate("back") } : {}),
          ...(chat.canGoForward ? { "Go forward": () => navigate("forward") } : {}),
          "Browse Space uploads": () => setPane("space"),
          "Code Review": () => setPane("review"),
          "Nero follow-ups": () => setNero(true),
          "Choose project folder": chat.chooseFolder,
          "Review changes and activity": () => showPanel("summary"),
          [chat.plan ? "Leave plan mode" : "Enter plan mode"]: () => chat.setPlan(!chat.plan),
          "Open interactive terminal": () => showPanel("terminal"),
          "Open browser": () => showPanel("browser"),
          "Open iOS Simulator": () => showPanel("simulator"),
          "Browse project files": () => showPanel("files"),
          "Manage tools and MCP servers": () => showPanel("tools"),
          "Attach text files, images or PDFs": pickFiles,
          "Ask Council": () => {
            showChat();
            chat.setDraft("/council " + chat.draft.replace(/^\/council\s*/, ""));
          },
          "Configure model roles": () => open("roles"),
          "Manage providers": () => open("providers"),
          "Keyboard shortcuts": () => open("keys"),
          "Switch theme": props.toggleTheme,
          Settings: () => open("account"),
          ...slash.actions,
        }}
      />
      {page && (
        <Settings
          {...props}
          runtimeTab={runtimeTab}
          page={page}
          change={setPage}
          close={close}
          cwd={cwd}
          changed={chat.refreshModels}
        />
      )}
      <AppLayout
        className="h-dvh min-h-0 w-full overflow-hidden"
        sidebarCollapsible="offcanvas"
        sidebarResizable
        sidebarDefaultSize={layout.left + "px"}
        sidebarOpen={historyOpen}
        onSidebarOpenChange={setHistoryOpen}
        sidebarMinSize="220px"
        sidebarMaxSize={32}
        sidebarResizeBehavior="preserve-pixel-size"
        asideResizable
        asideDefaultSize={layout.right + "px"}
        asideMinSize="288px"
        asideMaxSize={65}
        asideResizeBehavior="preserve-pixel-size"
        asideOpen={contextOpen}
        onAsideOpenChange={setContextOpen}
        sidebar={
          <>
            <Sidebar className="bg-surface">{menu}</Sidebar>
            <Sidebar.Mobile backdrop="opaque" className="bg-background">
              <Heading slot="title" className="sr-only">
                Chat history
              </Heading>
              {menu}
            </Sidebar.Mobile>
          </>
        }
        aside={
          <ContextPanel
            overlay={overlay}
            onWorkspace={chat.switchFolder}
            onComment={reuse}
            usage={chat.usage}
            tab={tab}
            onSelect={setTab}
            onFile={(file) => chat.addFiles([file])}
            open={contextOpen}
            onClose={() => setContextOpen(false)}
            cwd={cwd}
            model={chat.model?.label || "Default"}
            sessionId={session?.id}
            messages={chat.messages}
            files={chat.files}
            onAdd={pickFiles}
            onRemove={chat.removeFile}
          />
        }
      >
        <div className="@container flex h-dvh min-w-0 flex-col overflow-hidden bg-background">
          <header className="flex shrink-0 items-center gap-1 px-2 py-3 @min-[32rem]:gap-2 @min-[32rem]:px-4">
            <AppLayout.MenuToggle aria-label="Open chat history" />
            <Sidebar.Trigger aria-label="Toggle chat history" />
            <div className="hidden @min-[32rem]:flex" role="group" aria-label="Chat navigation">
              <Button
                isIconOnly
                variant="ghost"
                size="sm"
                aria-label="Go back"
                isDisabled={!pane && !chat.canGoBack}
                onPress={() => navigate("back")}
              >
                <ChevronLeft />
              </Button>
              <Button
                isIconOnly
                variant="ghost"
                size="sm"
                aria-label="Go forward"
                isDisabled={!chat.canGoForward}
                onPress={() => navigate("forward")}
              >
                <ChevronRight />
              </Button>
            </div>
            <Button
              variant="ghost"
              size="sm"
              className="min-w-0 max-w-[30%] shrink"
              onPress={chat.chooseFolder}
              aria-label="Choose project folder"
            >
              <FolderOpen />
              <span className="truncate" title={cwd}>
                {folder || "Choose folder"}
              </span>
            </Button>
            <span className="text-muted">/</span>
            <h1 className="min-w-0 flex-1 truncate text-sm font-medium">
              {pane ? (
                pane === "space" ? (
                  "Space"
                ) : (
                  "Code Review"
                )
              ) : session ? (
                <ChatMenu item={session} chat={chat}>
                  {sessionLabel}
                </ChatMenu>
              ) : (
                sessionLabel
              )}
            </h1>
            <Schedule
              key={session?.id}
              id={session?.id}
              chat={chat}
              neroOpen={nero}
              onCloseNero={() => setNero(false)}
            />
            <Button
              variant="ghost"
              size="sm"
              isIconOnly
              aria-label="Quick actions"
              onPress={() => setCommands(true)}
            >
              <Magnifier />
            </Button>
            <Button
              isIconOnly
              variant="ghost"
              size="sm"
              onPress={() => open("roles")}
              aria-label="Configure model roles"
              className="@max-[32rem]:hidden"
            >
              <Sliders />
            </Button>
            <Button
              isIconOnly
              variant="ghost"
              size="sm"
              onPress={() => open("account")}
              aria-label="Settings"
            >
              <Gear />
            </Button>
            <Button
              isIconOnly
              variant="ghost"
              size="sm"
              aria-label="Toggle context"
              aria-expanded={contextOpen}
              aria-controls="context-panel"
              onPress={() => setContextOpen((v) => !v)}
            >
              <LayoutSideContentRight />
            </Button>
            {pane && running && (
              <Button size="sm" variant="secondary" onPress={showChat}>
                {approval ? "Needs input" : "View run"}
              </Button>
            )}
          </header>
          {pane && (
            <motion.section
              key={pane + cwd}
              aria-label={pane === "space" ? "Space" : "Code Review"}
              className="flex min-h-0 flex-1 flex-col overflow-auto"
              initial={reduced ? false : { opacity: 0, y: 6 }}
              animate={{ opacity: 1, y: 0 }}
              transition={{ duration: 0.16, ease: "easeOut" }}
            >
              {pane === "space" ? (
                <Space chat={chat} close={showChat} />
              ) : (
                <CodeReview cwd={cwd} close={showChat} draft={reuse} />
              )}
            </motion.section>
          )}
          <motion.div
            className={pane ? "hidden" : "flex min-h-0 flex-1 flex-col"}
            inert={!!pane}
            initial={false}
            animate={{ opacity: pane ? 0 : 1 }}
            transition={{ duration: pane || reduced ? 0 : 0.14 }}
          >
            {chat.messages.length ? (
              <div key={session?.id} className="flex min-h-0 flex-1">
                <TurnBar messages={chat.messages} />
                <ChatConversation
                  className="min-h-0 min-w-0 flex-1"
                  aria-label="Conversation"
                  initial="instant"
                  resize="instant"
                >
                  <ChatConversation.Content className="mx-auto w-full max-w-3xl gap-7 px-6 py-8">
                    {chat.messages.map((row) => (
                      <TranscriptRow key={row.id} row={row} reuse={reuse} report={chat.setError} />
                    ))}
                    {chat.busy && !chat.run && !approval && (
                      <div role="status" className="flex items-center gap-2 text-sm">
                        <Spinner size="sm" />
                        {phase === "stopping"
                          ? "Stopping…"
                          : chat.waiting
                            ? "Still waiting for a response…"
                            : phase === "loading"
                              ? "Loading…"
                              : "Working…"}
                      </div>
                    )}
                  </ChatConversation.Content>
                  <ChatConversation.ScrollButton />
                </ChatConversation>
              </div>
            ) : (
              <div className="flex min-h-0 flex-1 flex-col items-center justify-end gap-3 overflow-hidden px-5 pb-5 text-center [@media(max-height:560px)]:pb-1">
                {phase === "loading" ? (
                  <Spinner />
                ) : (
                  <>
                    <img
                      className="[@media(max-height:560px)]:hidden"
                      width="48"
                      height="48"
                      src="/conduit-logo.png"
                      alt=""
                    />
                    <h2 className="text-2xl font-semibold tracking-tight">What are we building?</h2>
                    <p className="max-w-full truncate text-sm [@media(max-height:560px)]:hidden">
                      {folder ? "Working in " + folder : "Choose a project folder to get started"}
                    </p>
                  </>
                )}
              </div>
            )}
            <div className="mx-auto flex max-h-[65dvh] w-full max-w-3xl shrink-0 flex-col gap-3 overflow-auto px-5 pt-2 pb-6">
              {chat.error && (
                <Alert role="alert" status="danger">
                  <Alert.Content className="min-w-0 [overflow-wrap:anywhere]">
                    <Alert.Title>{chat.error}</Alert.Title>
                  </Alert.Content>
                  {!chat.busy && (
                    <Button
                      size="sm"
                      variant="secondary"
                      onPress={session ? () => chat.resume(session) : chat.reload}
                    >
                      Reload
                    </Button>
                  )}
                  <Button
                    isIconOnly
                    variant="ghost"
                    aria-label="Dismiss error"
                    onPress={() => chat.setError("")}
                  >
                    <Xmark />
                  </Button>
                </Alert>
              )}
              {approval?.decision ? (
                <DecisionCard key={approval.requestId} chat={chat} />
              ) : (
                approval && (
                  <ApprovalCard
                    key={approval.requestId}
                    role="alert"
                    questions={[{ id: approval.requestId, title: `Allow ${approval.toolName}?` }]}
                  >
                    <ApprovalCard.Header>
                      <ApprovalCard.Title />
                    </ApprovalCard.Header>
                    <p>{approval.description}</p>
                    <pre className="max-h-[18dvh] overflow-auto text-xs whitespace-pre-wrap [overflow-wrap:anywhere]">
                      {JSON.stringify(approval.input, null, 2)}
                    </pre>
                    <ApprovalCard.Footer>
                      <ApprovalCard.Actions>
                        <Button
                          isDisabled={chat.answering}
                          variant="outline"
                          onPress={() => chat.answer("deny")}
                        >
                          Deny
                        </Button>
                        <Button isDisabled={chat.answering} onPress={() => chat.answer("allow")}>
                          Allow once
                        </Button>
                      </ApprovalCard.Actions>
                    </ApprovalCard.Footer>
                  </ApprovalCard>
                )
              )}
              <DropZone hidden className="hidden">
                <DropZone.Input
                  ref={fileInput}
                  aria-label="Choose text files, images or PDFs"
                  multiple
                  onSelect={(selected) => void chat.addFiles(Array.from(selected))}
                />
              </DropZone>
              <AnimatePresence initial={false}>
                {chat.files.length > 0 && (
                  <Reveal className="min-w-0">
                    <div className="flex gap-2 overflow-x-auto p-1">
                      <AnimatePresence initial={false}>
                        {chat.files.map((file, i) => (
                          <Reveal horizontal className="shrink-0" key={attachmentKey(file)}>
                            <ChatAttachment
                              surface="composer"
                              name={file.name}
                              mimeType={file.mediaType}
                              src={imageURL(file)}
                              size={file.size}
                              className="shrink-0"
                            >
                              <ChatAttachment.Preview />
                              <ChatAttachment.Info>
                                <ChatAttachment.Name />
                                <ChatAttachment.Size />
                              </ChatAttachment.Info>
                              <ChatAttachment.Remove
                                aria-label={"Remove attachment " + file.name}
                                onPress={() => chat.removeFile(i)}
                              />
                            </ChatAttachment>
                          </Reveal>
                        ))}
                      </AnimatePresence>
                    </div>
                  </Reveal>
                )}
              </AnimatePresence>
              {chat.run && !approval && (
                <RunStatus
                  key={chat.run.runId}
                  cwd={cwd}
                  provider={chat.model?.planUsage ? chat.model.provider : undefined}
                  run={chat.run}
                  active={running}
                  stopping={phase === "stopping"}
                />
              )}
              {chat.waiting && !approval && phase === "running" && (
                <Alert role="status" status="warning">
                  <Alert.Content>
                    <Alert.Title>No progress reported for 15 seconds.</Alert.Title>
                  </Alert.Content>
                  <Button size="sm" variant="secondary" onPress={chat.newChat}>
                    New chat
                  </Button>
                </Alert>
              )}
              <QueuePanel key={session?.id} chat={chat} />
              {suggest && <Suggestions chat={chat} change={recall.change} close={closeSuggestion} />}
              <PromptInput
                onDragOver={(e) => {
                  if (!e.dataTransfer.types.includes("Files")) return;
                  e.preventDefault();
                  e.dataTransfer.dropEffect = "copy";
                  setDropping(true);
                }}
                onDragLeave={(e) => {
                  if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDropping(false);
                }}
                onDrop={(e) => {
                  if (!e.dataTransfer.types.includes("Files")) return;
                  e.preventDefault();
                  void chat.addFiles(Array.from(e.dataTransfer.files));
                }}
                lockInputOnRun={false}
                allowSubmitWhileRunning={phase === "running"}
                value={chat.draft}
                onValueChange={recall.change}
                status={running ? "streaming" : "ready"}
                onSubmit={() => {
                  setSuggest(false);
                  slash.submit();
                }}
                isDisabled={!cwd || phase === "loading" || phase === "starting"}
                maxHeight="20dvh"
              >
                <PromptInput.Shell className="relative">
                  {slash.localStatus}
                  {dropping && (
                    <div
                      role="status"
                      className="pointer-events-none absolute inset-0 z-10 grid place-items-center bg-surface"
                    >
                      Drop text files, images or PDFs here
                    </div>
                  )}
                  <PromptInput.Content>
                    <PromptInput.TextArea
                      aria-label="Message Conduit"
                      onPaste={(e) => {
                        if (!e.clipboardData.files.length) return;
                        e.preventDefault();
                        void chat.addFiles(Array.from(e.clipboardData.files));
                      }}
                      onKeyDownCapture={recall.key}
                      placeholder={
                        chat.plan
                          ? "Plan a change without implementing it…"
                          : running
                            ? "Queue a follow-up…"
                            : "Ask Conduit to plan, build or debug…"
                      }
                    />
                  </PromptInput.Content>
                  <PromptInput.Toolbar className="justify-end">
                    <PromptInput.ToolbarStart className="flex min-w-0 flex-1 items-center">
                      <Button
                        isIconOnly
                        variant="ghost"
                        size="sm"
                        aria-label="Attach text files, images or PDFs"
                        isDisabled={chat.reading}
                        onPress={pickFiles}
                      >
                        <Paperclip />
                      </Button>
                      <Button
                        size="sm"
                        isIconOnly
                        variant="ghost"
                        aria-label="Complete draft"
                        aria-expanded={suggest}
                        onPress={() => setSuggest(!suggest)}
                      >
                        <Sparkles />
                      </Button>
                      <ToggleButton
                        size="sm"
                        className="mr-auto shrink-0"
                        aria-label="Plan mode"
                        isSelected={chat.plan}
                        onChange={chat.setPlan}
                      >
                        <ListCheck /> Plan
                      </ToggleButton>
                      <ModelPicker
                        model={chat.model}
                        models={chat.models}
                        select={chat.selectModel}
                        effort={chat.effort}
                        setEffort={chat.setEffort}
                        existing={!!session}
                        disabled={chat.busy}
                        configure={() => open("roles")}
                      />
                    </PromptInput.ToolbarStart>
                    <PromptInput.ToolbarEnd>
                      {phase === "running" && (chat.draft.trim() || chat.files.length > 0) && (
                        <Button
                          size="sm"
                          isIconOnly
                          variant="secondary"
                          aria-label="Queue message"
                          isDisabled={chat.queuing || chat.reading}
                          onPress={slash.submit}
                        >
                          <CommentPlus />
                        </Button>
                      )}
                      {phase === "stopping" ? (
                        <Spinner size="sm" aria-label="Waiting for cancellation" />
                      ) : running ? (
                        <Button size="sm" isIconOnly aria-label="Stop response" onPress={chat.stop}>
                          <Square fill="currentColor" />
                        </Button>
                      ) : (
                        <PromptInput.Send aria-label="Send message" isDisabled={!cwd || chat.reading || phase === "loading" || phase === "starting" || (!chat.draft.trim() && !chat.files.length)} />
                      )}
                    </PromptInput.ToolbarEnd>
                  </PromptInput.Toolbar>
                </PromptInput.Shell>
              </PromptInput>
            </div>
            {!chat.messages.length && (
              <div className="flex min-h-12 flex-[1.2_1_0%] flex-wrap items-start justify-center gap-1 px-2">
                <Button size="sm" variant="secondary" onPress={() => showPanel("summary")}>
                  <CodeCompare />
                  Review changes
                </Button>
                <Button size="sm" variant="secondary" onPress={() => showPanel("files")}>
                  <Files />
                  Browse files
                </Button>
                <Button size="sm" variant="secondary" onPress={() => showPanel("tools")}>
                  <Wrench />
                  Tools
                </Button>
              </div>
            )}
          </motion.div>
        </div>
      </AppLayout>
    </>
  );
}
