import type { Message } from "./useChat";

type Call = NonNullable<Message["toolCalls"]>[number];
export interface Activity {
  id: string;
  title: string;
  status: string;
  detail?: string;
  output?: string;
}

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" ? (value as Record<string, unknown>) : {};
}
function text(value: unknown) {
  return typeof value === "string" ? value.trim() : "";
}
function result(raw: string) {
  try {
    return record(JSON.parse(raw));
  } catch {
    // Historical tool results can be truncated or plain text.
    return {};
  }
}

export function callStatus(call: Call) {
  if (call.isError) return "failed";
  if (call.pending) return "running";
  return call.output === undefined && call.pending === undefined ? "no result" : "completed";
}

// Reconstruct only what this conversation observed. TaskList can be filtered,
// and background jobs may continue outside the lifetime of a chat turn.
export function taskActivity(messages: Message[]) {
  const tasks = new Map<string, Activity>();
  const agents = new Map<string, Activity>();
  const jobs = new Map<string, Activity>();
  let todos: Activity[] = [];

  function merge(id: string, data: Record<string, unknown>) {
    if (!id) return;
    if (data.status === "deleted") {
      tasks.delete(id);
      return;
    }
    const prev = tasks.get(id);
    tasks.set(id, {
      id,
      title: text(data.subject) || prev?.title || id,
      status: text(data.status) || prev?.status || "pending",
      detail: text(data.description) || prev?.detail,
      output: text(data.output) || prev?.output,
    });
  }

  for (const message of messages) {
    const notice =
      /^<task-notification>\s*<task-id>([^<]+)<\/task-id>\s*<status>(completed|failed|killed)<\/status>/.exec(
        message.content,
      );
    if (notice) {
      const item = jobs.get(notice[1]) ?? agents.get(notice[1]);
      if (item) item.status = notice[2];
    }
    for (const call of message.toolCalls ?? []) {
      const input = record(call.input);
      const output = call.output;
      if (call.name === "Task" || call.name === "Agent") {
        const launched = /^Teammate ".+" launched \(id: (.+)\)\.$/.exec(output ?? "");
        const id = launched?.[1] || call.id;
        agents.set(id, {
          id,
          title: text(input.description) || text(input.name) || text(input.subagent_type) || "Subagent",
          detail: [text(input.role) || text(input.subagent_type), text(input.prompt)]
            .filter(Boolean)
            .join("\n"),
          status: launched ? "launched" : callStatus(call),
          output,
        });
        continue;
      }
      if (call.pending || call.isError || !output) continue;
      if (call.name === "Bash") {
        const id = /^Command running in background with ID: (\S+)\. Output is being written to:/.exec(
          output,
        )?.[1];
        if (id)
          jobs.set(id, {
            id,
            title: text(input.description) || text(input.command) || id,
            detail: text(input.command),
            status: "launched",
          });
      } else if (call.name === "BashOutput") {
        const status = /^Status: (running|completed|failed|killed)\b/.exec(output)?.[1];
        const id = text(input.bash_id);
        if (id && status) jobs.set(id, { id, title: id, ...jobs.get(id), status, output });
      } else if (call.name === "TodoWrite" && Array.isArray(input.todos)) {
        todos = input.todos
          .map(record)
          .filter((t) => text(t.content))
          .map((t, i) => ({
            id: "todo-" + i,
            title: text(t.content),
            status: text(t.status) || "pending",
          }));
      } else if (call.name.startsWith("Task") || call.name === "KillBash" || call.name === "KillShell") {
        const data = result(output);
        const id = text(input.taskId) || text(input.task_id) || text(input.shell_id);
        switch (call.name) {
          case "TaskCreate":
          case "TaskGet": {
            const task = record(data.task);
            if (call.name === "TaskGet" && data.task === null) tasks.delete(id);
            else merge(text(task.id), { description: input.description, ...task });
            break;
          }
          case "TaskList":
            if (Array.isArray(data.tasks)) {
              const rows = data.tasks.map(record);
              const ids = new Set(rows.map((t) => text(t.id)));
              if (!input.status && !ids.has(""))
                for (const key of tasks.keys()) if (!ids.has(key)) tasks.delete(key);
              for (const task of rows) merge(text(task.id), task);
            }
            break;
          case "TaskUpdate":
          case "TaskOutput":
            if (data.success === true) merge(id, input);
            break;
          case "KillShell":
          case "KillBash":
          case "TaskStop":
            if (data.success !== true || !id) break;
            if (jobs.has(id) || data.task_id)
              jobs.set(id, {
                id,
                title: text(data.command) || id,
                ...jobs.get(id),
                status: text(data.status) || "killed",
              });
            else merge(id, { status: "cancelled" });
        }
      }
    }
  }
  return { tasks: [...tasks.values(), ...todos], agents: [...agents.values()], jobs: [...jobs.values()] };
}
