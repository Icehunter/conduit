import { AnimatePresence } from "motion/react";
import { Reveal } from "./workspaceMotion";
import { useEffect, useRef, useState } from "react";
import { FaceRobot, ListCheck, Terminal, BranchesRight, Plus } from "@gravity-ui/icons";
import { AgentProgress, InlineSelect } from "@heroui-pro/react";
import { request } from "./api";
import { Button, Label, ListBox, Switch, Chip, Disclosure, ScrollShadow, TextArea } from "@heroui/react";
import { taskActivity, type Activity } from "./taskHistory";
import type { Message } from "./useChat";

function ActivityIcon({ title }: { title: string }) {
  const Icon =
    title === "Subagents"
      ? FaceRobot
      : title === "Background commands"
        ? Terminal
        : title === "Tasks"
          ? ListCheck
          : BranchesRight;
  return <Icon aria-hidden />;
}

function Group({ title, items }: { title: string; items: Activity[] }) {
  const [showAll, setShowAll] = useState(false);
  if (!items.length) return null;
  const done = items.filter((item) => item.status === "completed").length;
  const compact = items.length > 4 && items.every((item) => statusFor(item.status) === "complete");
  return (
    <section aria-label={title} className="py-3">
      <header className="mb-2 flex min-h-8 items-center justify-between gap-2">
        <h3 className="flex items-center gap-2 font-medium">
          <ActivityIcon title={title} />
          {title}
        </h3>
        <small className="shrink-0 text-xs" aria-live="polite">
          {done} of {items.length} done
        </small>
      </header>
      {title === "Background commands" && <p className="mb-2 text-xs">Last reported in chat</p>}
      <AnimatePresence initial={false}>
        {(!compact || showAll ? items : items.slice(-4)).map((item) => (
          <Reveal key={item.id}>
            <Disclosure>
              <Disclosure.Heading>
                <Disclosure.Trigger className="flex min-h-9 w-full items-center gap-2 text-start">
                  <span className="flex-1 truncate" title={item.title}>
                    {item.title}
                  </span>
                  <Chip
                    size="sm"
                    variant="soft"
                    color={item.status === "failed" ? "danger" : "default"}
                    className="capitalize"
                  >
                    {item.status.replace(/_/g, " ")}
                  </Chip>
                  <Disclosure.Indicator />
                </Disclosure.Trigger>
              </Disclosure.Heading>
              <Disclosure.Content>
                <Disclosure.Body>
                  <ScrollShadow
                    tabIndex={0}
                    role="region"
                    aria-label={item.title}
                    className="max-h-64 space-y-2 whitespace-pre-wrap wrap-anywhere"
                  >
                    <p>{item.title}</p>
                    {item.detail && item.detail !== item.title && <p>{item.detail}</p>}
                    {item.output && <p>{item.output}</p>}
                  </ScrollShadow>
                </Disclosure.Body>
              </Disclosure.Content>
            </Disclosure>
          </Reveal>
        ))}
      </AnimatePresence>
      {compact && (
        <Button
          size="sm"
          variant="secondary"
          className="mt-2 w-full"
          aria-expanded={showAll}
          onPress={() => setShowAll((v) => !v)}
        >
          {showAll ? "Show fewer" : "Show " + (items.length - 4) + " earlier " + title.toLowerCase()}
        </Button>
      )}
    </section>
  );
}

type Live = Activity & { started?: number; replayable?: boolean; modelReplay?: boolean; cached?: number };
type Modes = {
  coordinator: boolean;
  teams: boolean;
  ultracode: boolean;
  isolation?: string;
  effort?: string;
};
type Snapshot = {
  trusted?: boolean;
  modes?: Modes;
  teammates?: string[];
  saved?: string[];
  tasks?: Live[];
  agents?: Live[];
  jobs?: Live[];
  workflows?: Live[];
};
function statusFor(status: string) {
  switch (status) {
    case "running":
    case "in_progress":
    case "stopping":
      return "active";
    case "completed":
      return "complete";
    case "failed":
      return "error";
    case "killed":
    case "cancelled":
      return "skipped";
    default:
      return "pending";
  }
}

function Replay({ item, replay, busy }: { item: Live; replay: (id: string) => void; busy: boolean }) {
  const [message, setMessage] = useState("");
  if (item.modelReplay) {
    const instruction =
      "Resume this workflow with the Workflow tool using " + JSON.stringify({ resumeFromRunId: item.id });
    return (
      <>
        <Button
          size="sm"
          variant="secondary"
          onPress={async () => {
            try {
              await navigator.clipboard.writeText(instruction);
              setMessage("Copied. Paste into this chat to resume.");
            } catch {
              setMessage(instruction);
            }
          }}
        >
          Copy resume prompt
        </Button>
        {message && (
          <p role="status" className="text-xs wrap-anywhere">
            {message}
          </p>
        )}
      </>
    );
  }
  if (!item.replayable) return null;
  return (
    <Disclosure>
      <Disclosure.Heading>
        <Disclosure.Trigger className="flex items-center gap-2">
          Replay workflow <Disclosure.Indicator />
        </Disclosure.Trigger>
      </Disclosure.Heading>
      <Disclosure.Content>
        <Disclosure.Body className="space-y-2">
          <p className="text-sm">
            Reuse matching results. Missing prompts go to your model and may incur charges.
          </p>
          <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => replay(item.id)}>
            Confirm replay
          </Button>
        </Disclosure.Body>
      </Disclosure.Content>
    </Disclosure>
  );
}

function LiveGroup({
  title,
  items,
  stop,
  replay,
  busy,
}: {
  replay?: (id: string) => void;
  busy?: boolean;
  title: string;
  items?: Live[];
  stop: (id: string) => void;
}) {
  if (!items?.length) return null;
  const running = items.some((item) => ["active", "pending"].includes(statusFor(item.status)));
  const failed = items.some((item) => item.status === "failed");
  const interrupted = items.some((item) => statusFor(item.status) === "skipped");
  return (
    <AgentProgress
      size="sm"
      defaultExpanded={running || items.length <= 4}
      collapseOnComplete={false}
      status={running ? "running" : failed ? "error" : interrupted ? "stopped" : "complete"}
    >
      <AgentProgress.Header>
        <ActivityIcon title={title} />
        <AgentProgress.Title>{title}</AgentProgress.Title>
        <AgentProgress.Summary />
        <AgentProgress.Indicator />
      </AgentProgress.Header>
      <AgentProgress.Content>
        <AgentProgress.List>
          {items.map((item) => (
            <AgentProgress.Task
              key={item.id}
              status={statusFor(item.status)}
              elapsed={
                item.started && item.status === "running"
                  ? Math.max(0, Math.floor((Date.now() - item.started) / 1000)) + "s"
                  : undefined
              }
            >
              <AgentProgress.TaskIndicator />
              <AgentProgress.TaskContent>
                <AgentProgress.TaskTitle>{item.title}</AgentProgress.TaskTitle>
                <AgentProgress.TaskMeta>{item.status.replace(/_/g, " ")}</AgentProgress.TaskMeta>
                {item.detail && <AgentProgress.TaskDescription>{item.detail}</AgentProgress.TaskDescription>}
                {!!item.cached && <p className="text-xs text-muted">{item.cached} reused</p>}
                {replay && !["active", "pending"].includes(statusFor(item.status)) && (
                  <Replay item={item} replay={replay} busy={!!busy || running} />
                )}
                {!!item.output && (
                  <Disclosure>
                    <Disclosure.Heading>
                      <Disclosure.Trigger className="flex items-center gap-2">
                        <Terminal aria-hidden />
                        Log <Disclosure.Indicator />
                      </Disclosure.Trigger>
                    </Disclosure.Heading>
                    <Disclosure.Content>
                      <Disclosure.Body>
                        <ScrollShadow
                          role="region"
                          aria-label={item.title}
                          tabIndex={0}
                          className="max-h-48 whitespace-pre-wrap wrap-anywhere"
                        >
                          {item.output}
                        </ScrollShadow>
                      </Disclosure.Body>
                    </Disclosure.Content>
                  </Disclosure>
                )}
                {item.status === "running" && (
                  <AgentProgress.TaskActions>
                    <Button
                      size="sm"
                      variant="danger-soft"
                      onPress={() => stop(item.id)}
                      aria-label={"Stop " + item.title}
                    >
                      Stop
                    </Button>
                  </AgentProgress.TaskActions>
                )}
              </AgentProgress.TaskContent>
            </AgentProgress.Task>
          ))}
        </AgentProgress.List>
      </AgentProgress.Content>
    </AgentProgress>
  );
}

export default function TaskActivity({ messages, sessionId }: { messages: Message[]; sessionId?: string }) {
  const { tasks, agents, jobs } = taskActivity(messages);
  const [live, setLive] = useState<Snapshot>({});
  const [error, setError] = useState("");
  const [draft, setDraft] = useState("");
  const [saved, setSaved] = useState<string[]>([]);
  const [selected, select] = useState("");
  const [args, setArgs] = useState("");
  const revision = useRef(0);
  const [starting, setStarting] = useState(false);
  const prompts = draft
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
  const [offline, setOffline] = useState(false);
  const path = sessionId && "/api/sessions/" + encodeURIComponent(sessionId) + "/activity";
  useEffect(() => {
    if (!path) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    let discover = true;
    async function poll(url: string) {
      try {
        const atStart = revision.current;
        const snapshot = await request<Snapshot>(
          url + (discover ? "?discover=1" : ""),
          undefined,
          4500,
          controller.signal,
        );
        if (!controller.signal.aborted) {
          if (discover) setSaved(snapshot.saved ?? []);
          discover = !snapshot.trusted;
          if (revision.current === atStart) setLive(snapshot);
          setOffline(false);
        }
      } catch {
        if (!controller.signal.aborted) setOffline(true);
      } finally {
        if (!controller.signal.aborted) timer = setTimeout(() => void poll(url), 2000);
      }
    }
    void poll(path);
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [path]);

  async function configure<K extends keyof Modes>(key: K, enabled: Modes[K]) {
    if (!path || starting || !live.modes) return;
    setStarting(true);
    setError("");
    try {
      const modes = await request<Modes>(
        path + "/workflows",
        { consent: true, modes: { ...live.modes, [key]: enabled } },
        10000,
      );
      revision.current++;
      setLive((old) => ({ ...old, modes }));
    } catch (e) {
      setError(String(e));
    } finally {
      setStarting(false);
    }
  }
  async function startWorkflow(resume?: string) {
    if (!path || starting) return;
    setStarting(true);
    setError("");
    try {
      const body = resume
        ? { consent: true, resume }
        : selected
          ? { name: selected, args: args.trim() ? JSON.parse(args) : {}, consent: true }
          : { prompts, consent: true };
      const { id } = await request<{ id: string }>(path + "/workflows", body, 10000);
      revision.current++;
      setLive((old) => ({
        ...old,
        workflows: [
          { id, title: resume ? "Replaying workflow" : selected || "Parallel prompts", status: "running" },
          ...(old.workflows ?? []).filter((item) => item.id !== id),
        ],
      }));
      if (!resume) {
        setArgs("");
        setDraft("");
      }
    } catch (e) {
      setError(String(e));
    } finally {
      setStarting(false);
    }
  }

  async function stop(id: string) {
    if (!path) return;
    setError("");
    try {
      await request(path + "/" + encodeURIComponent(id) + "/stop", {}, 5000);
    } catch (e) {
      setError(String(e));
    }
  }
  return (
    <>
      {offline && <p role="status">Live activity unavailable. Showing last known state.</p>}
      {error && <p role="alert">{error}</p>}
      {path && (
        <Disclosure>
          <Disclosure.Heading>
            <Disclosure.Trigger className="flex w-full items-center justify-between py-2">
              <span className="flex items-center gap-2">
                <Plus aria-hidden />
                New workflow
              </span>{" "}
              <Disclosure.Indicator />
            </Disclosure.Trigger>
          </Disclosure.Heading>
          <Disclosure.Content>
            <Disclosure.Body className="space-y-2">
              {live.trusted && live.modes ? (
                <>
                  <p className="text-sm text-muted">
                    Settings stay with this chat. Teams need Task and SendMessage outside Plan mode. Turning
                    teams off clears the roster. Additional agents may increase costs.
                  </p>
                  {(
                    [
                      ["coordinator", "Coordinator"],
                      ["teams", "Agent teams"],
                      ["ultracode", "Ultracode · prefer workflows"],
                    ] as const
                  ).map(([key, label]) => (
                    <Switch
                      key={key}
                      aria-label={label}
                      isSelected={live.modes?.[key]}
                      isDisabled={starting}
                      onChange={(v) => void configure(key, v)}
                    >
                      <Switch.Content>
                        <Switch.Control>
                          <Switch.Thumb />
                        </Switch.Control>
                        <Label>{label}</Label>
                      </Switch.Content>
                    </Switch>
                  ))}
                  {live.modes.teams && !!live.teammates?.length && (
                    <section aria-label="Saved teammates" className="flex flex-wrap gap-1">
                      {live.teammates.map((name) => (
                        <Chip key={name} size="sm" variant="soft">
                          {name}
                        </Chip>
                      ))}
                    </section>
                  )}
                  {(["isolation", "effort"] as const).map((key) => {
                    const label = key === "isolation" ? "Workflow isolation" : "Workflow effort";
                    const choices =
                      key === "isolation"
                        ? ["default", "worktree"]
                        : ["default", "low", "normal", "high", "max"];
                    return (
                      <InlineSelect
                        key={key}
                        aria-label={label}
                        className="w-full min-w-0"
                        value={live.modes?.[key] || "default"}
                        isDisabled={starting}
                        onChange={(value) => void configure(key, value === "default" ? "" : String(value))}
                      >
                        <Label>{label}</Label>
                        <InlineSelect.Trigger className="w-full justify-between">
                          <InlineSelect.Value />
                          <InlineSelect.Indicator />
                        </InlineSelect.Trigger>
                        <InlineSelect.Popover>
                          <ListBox>
                            {choices.map((value) => (
                              <ListBox.Item key={value} id={value} textValue={value}>
                                {value[0].toUpperCase() + value.slice(1)}
                                <ListBox.ItemIndicator />
                              </ListBox.Item>
                            ))}
                          </ListBox>
                        </InlineSelect.Popover>
                      </InlineSelect>
                    );
                  })}
                  {!!live.modes.effort && (
                    <p className="text-xs text-muted">
                      Overrides workflow requests. Available levels depend on your model.
                    </p>
                  )}
                  {live.modes.isolation === "worktree" && (
                    <p className="text-xs text-muted">
                      Open the trusted Git root. Each chat workflow agent gets a separate checkout of HEAD
                      with file tools only. Changed worktrees are kept. Tool-free prompts use no files.
                    </p>
                  )}
                  {saved.length > 0 && (
                    <InlineSelect
                      aria-label="Workflow"
                      className="w-full min-w-0"
                      value={selected ? "saved:" + selected : "parallel"}
                      isDisabled={starting}
                      onChange={(key) => select(key === "parallel" ? "" : String(key).slice(6))}
                    >
                      <Label>Workflow</Label>
                      <InlineSelect.Trigger className="w-full justify-between">
                        <InlineSelect.Value />
                        <InlineSelect.Indicator />
                      </InlineSelect.Trigger>
                      <InlineSelect.Popover>
                        <ListBox>
                          <ListBox.Item id="parallel" textValue="Parallel prompts">
                            Parallel prompts
                            <ListBox.ItemIndicator />
                          </ListBox.Item>
                          {saved.map((name) => (
                            <ListBox.Item key={name} id={"saved:" + name} textValue={name}>
                              {name}
                              <ListBox.ItemIndicator />
                            </ListBox.Item>
                          ))}
                        </ListBox>
                      </InlineSelect.Popover>
                    </InlineSelect>
                  )}
                </>
              ) : (
                <p className="text-sm text-muted">
                  Trust this project to use orchestration and saved workflows.
                </p>
              )}
              {selected ? (
                <>
                  <p className="text-sm">
                    This saved script and nested workflows can send up to four plain prompts to your
                    Background or Default model. No tools or history. Provider fees may apply.
                  </p>
                  <TextArea
                    aria-label="Workflow arguments"
                    rows={3}
                    value={args}
                    disabled={starting}
                    placeholder="Optional JSON arguments"
                    onChange={(e) => setArgs(e.target.value)}
                  />
                </>
              ) : (
                <>
                  <p className="text-sm">
                    Run up to four independent prompts, one per line. Only these prompts go to your Background
                    model or its Default fallback. No tools, files or chat history. Provider fees may apply.
                  </p>
                  <TextArea
                    aria-label="Workflow prompts"
                    rows={3}
                    value={draft}
                    disabled={starting}
                    placeholder="One prompt per line"
                    onChange={(e) => setDraft(e.target.value)}
                  />
                  {prompts.length > 4 && <p role="alert">Enter at most four prompts.</p>}
                </>
              )}
              <Button
                size="sm"
                variant="secondary"
                onPress={() => void startWorkflow()}
                isDisabled={
                  starting ||
                  (selected ? !live.trusted : !prompts.length || prompts.length > 4) ||
                  live.workflows?.some((w) => w.status === "running")
                }
              >
                {starting ? "Starting…" : selected ? "Run saved workflow" : "Send prompts and run"}
              </Button>
            </Disclosure.Body>
          </Disclosure.Content>
        </Disclosure>
      )}
      <LiveGroup
        title="Workflows"
        items={live.workflows}
        stop={stop}
        replay={(id) => void startWorkflow(id)}
        busy={starting}
      />
      <LiveGroup title="Tasks" items={live.tasks} stop={stop} />
      <LiveGroup title="Subagents" items={live.agents} stop={stop} />
      <LiveGroup title="Background commands" items={live.jobs} stop={stop} />
      <Group title="Tasks" items={tasks.filter((t) => !live.tasks?.some((row) => row.id === t.id))} />
      {!live.agents?.length && <Group title="Subagents" items={agents} />}
      <Group
        title="Background commands"
        items={jobs.filter((j) => !live.jobs?.some((row) => row.id === j.id))}
      />
    </>
  );
}
