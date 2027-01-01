import { useEffect, useRef, useState } from "react";
import { Terminal, Play, CodeFork } from "@gravity-ui/icons";
import { Button, Disclosure, Form, Input, TextField } from "@heroui/react";
import { CodeBlock } from "@heroui-pro/react/code-block";
import { ApprovalCard, Loader } from "@heroui-pro/react";
import { request } from "./api";

interface Action {
  cwd: string;
  action: "stage" | "unstage" | "stage-hunk" | "unstage-hunk" | "save" | "worktree" | "terminal" | "shell";
  text?: string;
  path?: string;
  expected?: string;
  hunk?: number;
}

export function runWorkspace(action: Action, signal?: AbortSignal) {
  return request<{ output: string }>(
    "/api/context/action",
    { ...action, confirmed: true },
    action.action === "worktree" || action.action === "shell" ? 70000 : 12000,
    signal,
  );
}

export function GitAction({
  options,
  label,
  complete,
}: {
  options: Action;
  label: string;
  complete: (result: string) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  return (
    <>
      <Button
        variant="secondary"
        size="sm"
        isDisabled={busy}
        onPress={async () => {
          setBusy(true);
          setError("");
          try {
            complete((await runWorkspace(options)).output);
          } catch (e) {
            setError(String(e));
          } finally {
            setBusy(false);
          }
        }}
      >
        {!busy && options.action === "worktree" && <CodeFork aria-hidden />}
        {busy ? <Loader size="sm" label="Updating" /> : label}
      </Button>
      {error && (
        <p role="alert" className="wrap-anywhere">
          {error}
        </p>
      )}
    </>
  );
}

export function WorkspaceConsole({ cwd, openTerminal }: { cwd: string; openTerminal: () => void }) {
  const [command, setCommand] = useState("pwd");
  const [output, setOutput] = useState("");
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState("");
  const current = useRef<AbortController | null>(null);
  useEffect(() => () => current.current?.abort(), []);
  async function run(text: string, action: "terminal" | "shell") {
    if (current.current) return;
    setPending("");
    setBusy(true);
    setOutput("");
    const ctl = new AbortController();
    current.current = ctl;
    try {
      const result = await runWorkspace({ cwd, action, text }, ctl.signal);
      setOutput("$ " + text + "\n" + result.output);
    } catch (e) {
      setOutput(ctl.signal.aborted ? "Cancellation requested. Check any partial changes." : String(e));
    } finally {
      current.current = null;
      setBusy(false);
    }
  }
  return (
    <Disclosure className="py-2">
      <Disclosure.Heading>
        <Disclosure.Trigger className="flex min-h-9 w-full items-center justify-between">
          <span className="flex items-center gap-2">
            <Terminal aria-hidden />
            Terminal
          </span>
          <Disclosure.Indicator />
        </Disclosure.Trigger>
      </Disclosure.Heading>
      <Disclosure.Content>
        <Disclosure.Body className="flex flex-col gap-2 p-0">
          <Button size="sm" variant="secondary" onPress={openTerminal}>
            <Terminal aria-hidden /> Open interactive terminal
          </Button>
          <p className="text-xs">
            Shortcuts · pwd, ls, git status, git branch, git log, git worktree list. Other commands require
            approval and project trust.
          </p>
          <Form
            className="flex items-center gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              const text = command.trim();
              if (busy || pending || !text) return;
              if (["pwd", "ls", "git status", "git branch", "git log", "git worktree list"].includes(text))
                void run(text, "terminal");
              else setPending(text);
            }}
          >
            <TextField
              className="min-w-0 flex-1"
              aria-label="Terminal command"
              isDisabled={busy || !!pending}
              value={command}
              onChange={setCommand}
            >
              <Input className="w-full" />
            </TextField>
            <Button type="submit" size="sm" isDisabled={busy || !!pending || !command.trim()}>
              <Play aria-hidden /> Run
            </Button>
          </Form>
          {busy && (
            <div className="flex items-center justify-between gap-2">
              <Loader size="sm" label="Running" />
              <Button variant="danger-soft" size="sm" onPress={() => current.current?.abort()}>
                Cancel command
              </Button>
            </div>
          )}
          {pending && (
            <ApprovalCard role="alert" questions={[{ id: "bash", title: "Run Bash once?" }]}>
              <ApprovalCard.Header>
                <ApprovalCard.Title />
              </ApprovalCard.Header>
              <p className="text-xs wrap-anywhere">{cwd}</p>
              <pre className="max-h-40 overflow-auto text-sm whitespace-pre-wrap wrap-anywhere">
                {pending}
              </pre>
              <p className="text-xs">
                Runs with your local permissions for up to 60 seconds. Commands can change files outside the
                project. Leaving this panel requests cancellation.
              </p>
              <ApprovalCard.Footer>
                <ApprovalCard.Actions>
                  <Button size="sm" variant="ghost" onPress={() => setPending("")}>
                    Cancel
                  </Button>
                  <Button size="sm" onPress={() => void run(pending, "shell")}>
                    Run once
                  </Button>
                </ApprovalCard.Actions>
              </ApprovalCard.Footer>
            </ApprovalCard>
          )}
          {output && (
            <CodeBlock className="max-h-64 overflow-auto">
              <CodeBlock.Header>
                Output
                <CodeBlock.CopyButton code={output} />
              </CodeBlock.Header>
              <pre role="status" className="p-2 text-xs whitespace-pre-wrap">
                {output}
              </pre>
            </CodeBlock>
          )}
        </Disclosure.Body>
      </Disclosure.Content>
    </Disclosure>
  );
}

// Keep a static view of local markup. The inert template never loads resources.
// Drop URL-bearing attributes, nested browsing contexts and navigations before
// the separate opaque-origin document receives any content.
export function staticHTML(text: string) {
  const t = document.createElement("template");
  t.innerHTML = text;
  const allowed = new Set(
    "a article aside b blockquote br caption code details div em figcaption figure footer h1 h2 h3 h4 h5 h6 header hr i li main nav ol p pre section small span strong style summary table tbody td th thead tr ul".split(
      " ",
    ),
  );
  for (const node of t.content.querySelectorAll("*")) {
    if (!allowed.has(node.localName) || node.namespaceURI !== "http://www.w3.org/1999/xhtml") {
      node.remove();
      continue;
    }
    for (const attr of Array.from(node.attributes)) {
      if (!["class", "id", "style"].includes(attr.name)) node.removeAttribute(attr.name);
    }
  }
  return (
    `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'"><meta name="color-scheme" content="light dark">` +
    t.innerHTML
  );
}
