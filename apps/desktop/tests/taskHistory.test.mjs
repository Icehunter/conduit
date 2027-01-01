import test from "node:test";
import assert from "node:assert/strict";
import { taskActivity } from "../src/taskHistory.ts";

const call = (name, input, output, extra = {}) => ({
  name,
  input,
  output: typeof output === "string" ? output : JSON.stringify(output),
  ...extra,
});
const history = (...toolCalls) => taskActivity([{ content: "", toolCalls }]);
const create = call("TaskCreate", { description: "Details" }, { task: { id: "task_1", subject: "Build" } });
const update = (status, extra) => call("TaskUpdate", { taskId: "task_1", status }, { success: true }, extra);

test("only confirmed updates change task state", () => {
  const { tasks } = history(
    create,
    update("in_progress"),
    update("completed", { pending: true }),
    update("deleted", { isError: true }),
    call("TaskList", {}, "{truncated"),
    call("TaskList", { status: "completed" }, { tasks: [] }),
  );
  assert.equal(tasks.length, 1);
  assert.equal(tasks[0].status, "in_progress");
  assert.equal(tasks[0].detail, "Details");
  assert.deepEqual(history(create, update("deleted")).tasks, []);
  assert.deepEqual(history(create, call("TaskGet", { taskId: "task_1" }, { task: null })).tasks, []);
  assert.deepEqual(history(create, call("TaskList", {}, { tasks: [] })).tasks, []);
});

test("task snapshots and todo replacements coexist", () => {
  const todo = (status) =>
    call("TodoWrite", { todos: [{ content: "Check", status }] }, "Todos have been modified successfully");
  const { tasks } = history(
    todo("pending"),
    call("TaskList", {}, { tasks: [{ id: "task_1", subject: "Build", status: "pending" }] }),
    update("completed"),
    todo("in_progress"),
  );
  assert.deepEqual(
    tasks.map((t) => [t.title, t.status]),
    [
      ["Build", "completed"],
      ["Check", "in_progress"],
    ],
  );
});

test("agents report pending, failed, completed, launched and interrupted calls separately", () => {
  const { agents } = history(
    call("Task", { description: "Check" }, undefined, { id: "1", pending: true }),
    call("Agent", {}, "error", { id: "2", isError: true }),
    call("Task", {}, "ok", { id: "3" }),
    call("Task", {}, 'Teammate "A" launched (id: agent1).', { id: "4" }),
    call("Task", {}, undefined, { id: "5" }),
  );
  assert.deepEqual(
    agents.map((t) => t.status),
    ["running", "failed", "completed", "launched", "no result"],
  );
  assert.equal(agents[0].title, "Check");
});

test("background commands use the last observed status", () => {
  const launch = call(
    "Bash",
    { command: "test" },
    "Command running in background with ID: b1. Output is being written to: fixture.",
  );
  const read = call("BashOutput", { bash_id: "b1" }, "Status: running\n...");
  assert.equal(history(launch, read).jobs[0].status, "running");
  const stop = call("TaskStop", { task_id: "b1" }, { success: true, task_id: "b1", status: "killed" });
  assert.equal(history(launch, read, stop).jobs[0].status, "killed");
  const { jobs } = taskActivity([
    { content: "", toolCalls: [launch] },
    { content: "<task-notification>\n<task-id>b1</task-id>\n<status>completed</status>" },
  ]);
  assert.equal(jobs[0].status, "completed");
});
