import LanguageServerTest from "./LanguageServerTest";
import { useEffect, useRef, useState } from "react";
import {
  Button,
  Chip,
  Disclosure,
  Form,
  Input,
  Label,
  Modal,
  ScrollShadow,
  SearchField,
  Switch,
  TextArea,
  TextField,
} from "@heroui/react";
import { Loader, Segment } from "@heroui-pro/react";
import { PlugConnection, Plus, ArrowsRotateRight, TrashBin } from "@gravity-ui/icons";
import { request } from "./api";

type Item = { name: string; description: string };
type Server = {
  name: string;
  type: string;
  scope: string;
  endpoint: string;
  enabled: boolean;
  removable: boolean;
  blocked?: string;
  identity: string;
  needsApproval?: boolean;
  oauth?: boolean;
};
type Catalog = {
  tools: (Item & { enabled: boolean })[];
  servers: Server[];
  skills: Item[];
  agents: Item[];
  plugins: Item[];
  tested?: { name: string; tools: string[] };
};
type Change = {
  identity?: string;
  scope?: string;
  options?: Record<string, string>;
  action: "login" | "approve" | "deny" | "add" | "remove" | "test" | "server" | "tool";
  name: string;
  enabled?: boolean;
  type?: string;
  args?: string[];
  command?: string;
  url?: string;
};

function Toggle({
  name,
  enabled,
  busy,
  change,
}: {
  name: string;
  enabled: boolean;
  busy: boolean;
  change: (v: boolean) => void;
}) {
  return (
    <Switch
      size="sm"
      className="min-h-8 shrink-0 justify-center"
      aria-label={name}
      isSelected={enabled}
      isDisabled={busy}
      onChange={change}
    >
      <Switch.Content>
        <Switch.Control>
          <Switch.Thumb />
        </Switch.Control>
      </Switch.Content>
    </Switch>
  );
}

function ServerForm({
  save,
  cancel,
  busy,
  error,
}: {
  save: (v: Change) => void;
  cancel: () => void;
  busy: boolean;
  error: string;
}) {
  const [name, setName] = useState("");
  const [type, setType] = useState("stdio");
  const [command, setCommand] = useState("");
  const [url, setUrl] = useState("");
  const [value, setValue] = type === "stdio" ? [command, setCommand] : [url, setUrl];
  const [scope, setScope] = useState("local");
  const [advanced, setAdvanced] = useState("");
  const [problem, setProblem] = useState("");
  const [args, setArgs] = useState("");
  return (
    <Modal.Backdrop
      variant="blur"
      isOpen
      isDismissable={!busy}
      onOpenChange={(open) => {
        if (!open) cancel();
      }}
    >
      <Modal.Container placement="center" size="sm">
        <Modal.Dialog aria-label="Add MCP server">
          <Form
            className="flex min-h-0 flex-col"
            onSubmit={(event) => {
              event.preventDefault();
              let options: Record<string, string>;
              try {
                options = JSON.parse(advanced.trim() || "{}");
                if (
                  !options ||
                  typeof options !== "object" ||
                  Array.isArray(options) ||
                  Object.values(options).some((v) => typeof v !== "string")
                )
                  throw Error();
              } catch {
                setProblem("Enter a JSON object with string values.");
                return;
              }
              setProblem("");
              save({
                scope,
                options,
                action: "add",
                name: name.trim(),
                type,
                ...(type === "stdio"
                  ? { command: value.trim(), args: args.split("\n").filter(Boolean) }
                  : { url: value.trim() }),
              });
            }}
          >
            <Modal.Header>
              <Modal.Heading>Add MCP server</Modal.Heading>
            </Modal.Header>
            <Modal.Body className="space-y-3 text-foreground">
              <p className="text-sm">
                Enable only servers you trust. Enabling a local server allows it to run on your computer.
              </p>
              <TextField value={name} onChange={setName} isRequired autoFocus>
                <Label>Server name</Label>
                <Input placeholder="my-server" />
              </TextField>
              <Segment
                aria-label="Transport"
                selectedKey={type}
                onSelectionChange={(key) => {
                  setType(String(key));
                  setAdvanced("");
                  setProblem("");
                }}
                size="sm"
              >
                <Segment.Item id="stdio">Local</Segment.Item>
                <Segment.Item id="http">HTTP</Segment.Item>
                <Segment.Item id="sse">SSE</Segment.Item>
              </Segment>
              <p role="status" className="text-sm">
                {type === "stdio"
                  ? "Run a command on this computer using standard input and output."
                  : type === "http"
                    ? "Connect to a Streamable HTTP endpoint."
                    : "Connect to a server using server-sent events."}
              </p>
              <TextField isRequired value={value} onChange={setValue}>
                <Label>{type === "stdio" ? "Executable" : "Server URL"}</Label>
                <Input placeholder={type === "stdio" ? "/path/to/server" : "https://example.com/mcp"} />
              </TextField>
              {type === "stdio" && (
                <TextField value={args} onChange={setArgs}>
                  <Label>Arguments, one per line</Label>
                  <TextArea rows={3} />
                </TextField>
              )}
              <Segment
                aria-label="Save server for"
                selectedKey={scope}
                onSelectionChange={(k) => setScope(String(k))}
                size="sm"
              >
                <Segment.Item id="local">Private</Segment.Item>
                <Segment.Item id="user">All projects</Segment.Item>
                <Segment.Item id="project">Shared</Segment.Item>
              </Segment>
              <p className="text-xs">
                {scope === "local"
                  ? "Private to this checkout."
                  : scope === "user"
                    ? "Available in all your projects."
                    : "Writes .mcp.json, which can be committed to Git."}
              </p>
              <TextField value={advanced} onChange={setAdvanced}>
                <Label>{type === "stdio" ? "Environment variables (JSON)" : "HTTP headers (JSON)"}</Label>
                <TextArea rows={2} placeholder={'{"KEY":"value"}'} />
              </TextField>
              <p className="text-xs">Keep passwords and API keys out of these fields.</p>
              {problem && <p role="alert">{problem}</p>}
              {error && (
                <p role="alert" className="text-sm wrap-anywhere">
                  {error}
                </p>
              )}
            </Modal.Body>
            <Modal.Footer>
              <Button variant="ghost" isDisabled={busy} onPress={cancel}>
                Cancel
              </Button>
              <Button type="submit" isDisabled={busy || !name.trim() || !value.trim()}>
                Save server
              </Button>
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

// Settings and Context can display the same project at the same time.
const catalogUpdates = new Set<(project: string, catalog: Catalog) => void>();

export default function ToolPanel({ cwd, startAdding = false }: { cwd: string; startAdding?: boolean }) {
  const [data, setData] = useState<Catalog>();
  const [error, setError] = useState("");
  const [adding, setAdding] = useState(startAdding);
  const [removing, setRemoving] = useState("");
  const [busy, setBusy] = useState(false);
  const login = useRef<AbortController | null>(null);
  useEffect(() => () => login.current?.abort(), [cwd]);
  const [search, setSearch] = useState("");
  const current = useRef(0);
  const reading = useRef(false);
  const searchInput = useRef<HTMLInputElement>(null);
  const fromShortcut = useRef(startAdding);
  useEffect(() => {
    if (!adding && fromShortcut.current) {
      fromShortcut.current = false;
      searchInput.current?.focus();
    }
  }, [adding]);
  async function load(change?: Change) {
    const id = ++current.current;
    reading.current = !change;
    setError("");
    setBusy(true);
    try {
      login.current = change?.action === "login" ? new AbortController() : null;
      const next = await request<Catalog>(
        change ? "/api/tools" : "/api/tools?cwd=" + encodeURIComponent(cwd),
        change ? { cwd, ...change } : undefined,
        login.current ? 310000 : 30000,
        login.current?.signal,
      );
      if (change && change.action !== "test") {
        for (const update of catalogUpdates) update(cwd, next);
      }
      if (id !== current.current) return;
      setData(next);
      setRemoving("");
      if (change?.action === "add") {
        setAdding(false);
        setSearch("");
      }
    } catch (e) {
      if (id === current.current) setError(String(e));
    } finally {
      if (id === current.current) {
        reading.current = false;
        setBusy(false);
      }
    }
  }
  useEffect(() => {
    function update(project: string, catalog: Catalog) {
      if (project !== cwd) return;
      if (reading.current) {
        // An older GET must not replace the new catalog after a save.
        current.current++;
        reading.current = false;
        setBusy(false);
      }
      setError("");
      setData(catalog);
      setRemoving("");
    }
    catalogUpdates.add(update);
    if (cwd && !fromShortcut.current) void load();
    return () => {
      catalogUpdates.delete(update);
      current.current++;
    };
  }, [cwd]);
  const query = search.trim().toLowerCase();
  function matches(item: Item) {
    return (item.name + " " + item.description).toLowerCase().includes(query);
  }
  const tools = (data?.tools ?? []).filter(matches);
  const servers = (data?.servers ?? []).filter((server) =>
    [server.name, server.endpoint, server.type, server.scope].join(" ").toLowerCase().includes(query),
  );
  const groups = [
    ["Skills", data?.skills],
    ["Subagents", data?.agents],
    ["Plugins", data?.plugins],
  ] as const;
  return (
    <>
      <div
        className="py-3"
        onKeyDownCapture={(event) => {
          if (event.key !== "Escape" || event.nativeEvent.isComposing || !search) return;
          event.stopPropagation();
          event.preventDefault();
          setSearch("");
        }}
      >
        <SearchField
          value={search}
          onChange={(value) => {
            setRemoving("");
            setSearch(value);
          }}
          aria-label="Filter tools and extensions"
          className="w-full min-w-0"
        >
          <SearchField.Group className="w-full min-w-0">
            <SearchField.SearchIcon />
            <SearchField.Input ref={searchInput} placeholder="Search servers, tools, skills…" />
            <SearchField.ClearButton aria-label="Clear tool search" />
          </SearchField.Group>
        </SearchField>
      </div>
      <section aria-label="MCP servers" className="py-3 wrap-anywhere">
        <header className="mb-2 flex flex-wrap items-center justify-between gap-2">
          <h3 className="font-medium">MCP servers</h3>
          <div className="flex gap-1">
            <Button
              variant="ghost"
              size="sm"
              isIconOnly
              aria-label="Refresh tools"
              isDisabled={busy || !cwd}
              onPress={() => load()}
            >
              <ArrowsRotateRight aria-hidden />
            </Button>
            <Button
              variant="secondary"
              size="sm"
              isDisabled={!data || busy}
              onPress={() => {
                setError("");
                setRemoving("");
                setAdding(true);
              }}
            >
              <Plus aria-hidden />
              Add server
            </Button>
          </div>
        </header>
        {busy && !adding && (
          <Loader label={login.current ? "Complete sign-in in your browser" : "Updating tools"} />
        )}
        {busy && login.current && (
          <Button size="sm" variant="ghost" onPress={() => login.current?.abort()}>
            Cancel sign-in
          </Button>
        )}
        {error && !adding && <div role="alert">{error}</div>}
        {!cwd && <p>Choose a project folder</p>}
        {data &&
          !servers.length &&
          (query ? (
            <p role="status">No matching servers</p>
          ) : (
            <p>Connect local or remote tools to this project.</p>
          ))}
        {data &&
          servers.map((s) => (
            <div className="space-y-2 py-2" key={s.name}>
              <div className="flex items-center gap-2">
                <PlugConnection aria-hidden />
                <strong className="flex-1 truncate" title={s.name}>
                  {s.name}
                </strong>
                <Toggle
                  name={"Enable server " + s.name}
                  enabled={s.enabled}
                  busy={busy || (!!s.blocked && !s.enabled)}
                  change={(enabled) =>
                    load({ action: "server", name: s.name, identity: s.identity, enabled })
                  }
                />
              </div>
              <p>
                {s.scope} · {s.type === "stdio" ? "Local command" : s.type.toUpperCase()} · {s.endpoint}
              </p>
              {s.blocked && <p>{s.blocked}</p>}
              <div
                className="flex flex-wrap items-center gap-1"
                onKeyDownCapture={(event) => {
                  if (event.key !== "Escape" || event.nativeEvent.isComposing || removing !== s.name || busy)
                    return;
                  event.stopPropagation();
                  event.preventDefault();
                  setRemoving("");
                }}
              >
                {s.needsApproval && (
                  <>
                    <Button
                      size="sm"
                      variant="secondary"
                      isDisabled={busy}
                      onPress={() => load({ action: "approve", name: s.name, identity: s.identity })}
                    >
                      Approve project server
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      isDisabled={busy}
                      onPress={() => load({ action: "deny", name: s.name, identity: s.identity })}
                    >
                      Deny
                    </Button>
                  </>
                )}
                {s.enabled && s.oauth && (
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={busy}
                    onPress={() => load({ action: "login", name: s.name, identity: s.identity })}
                  >
                    Sign in with OAuth
                  </Button>
                )}
                {s.enabled && !s.blocked && (
                  <Button
                    size="sm"
                    variant="secondary"
                    isDisabled={busy}
                    onPress={() => load({ action: "test", name: s.name })}
                  >
                    Test connection
                  </Button>
                )}
                {s.removable &&
                  (removing === s.name ? (
                    <>
                      <Button
                        size="sm"
                        variant="danger"
                        isDisabled={busy}
                        onPress={() => load({ action: "remove", name: s.name, identity: s.identity })}
                      >
                        Remove server
                      </Button>
                      <Button
                        autoFocus
                        size="sm"
                        variant="ghost"
                        isDisabled={busy}
                        onPress={() => setRemoving("")}
                      >
                        Cancel
                      </Button>
                    </>
                  ) : (
                    <Button
                      size="sm"
                      variant="ghost"
                      isIconOnly
                      aria-label={"Remove server " + s.name}
                      isDisabled={busy}
                      onPress={() => setRemoving(s.name)}
                    >
                      <TrashBin aria-hidden />
                    </Button>
                  ))}
              </div>
              {data.tested?.name === s.name && (
                <p role="status">
                  Connected · {data.tested.tools.length} tools
                  <br />
                  {data.tested.tools.join(", ")}
                </p>
              )}
            </div>
          ))}
      </section>
      <section aria-label="Project tools" className="py-3 wrap-anywhere">
        <header className="mb-2 flex min-h-8 items-center justify-between gap-2">
          <h3 className="font-medium">Project tools</h3>
          <Chip size="sm" variant="soft">
            {data?.tools?.filter((t) => t.enabled).length ?? 0} enabled
          </Chip>
        </header>
        <p className="my-2 text-xs">Changes apply on the next turn. Permission checks still apply.</p>
        {groups.map(([title, items]) => {
          const rows = (items ?? []).filter(matches);
          return (
            rows.length > 0 && (
              <Disclosure key={title + Boolean(query)} defaultExpanded={Boolean(query)} className="mb-1">
                <Disclosure.Heading>
                  <Disclosure.Trigger className="flex min-h-9 w-full items-center gap-2">
                    {title} · {rows.length}
                    <Disclosure.Indicator />
                  </Disclosure.Trigger>
                </Disclosure.Heading>
                <Disclosure.Content>
                  <Disclosure.Body>
                    {rows.map((row, i) => (
                      <div className="my-2" key={i}>
                        <strong>{row.name}</strong>
                        <p>{row.description}</p>
                      </div>
                    ))}
                  </Disclosure.Body>
                </Disclosure.Content>
              </Disclosure>
            )
          );
        })}
        {tools.map((tool) => (
          <div key={tool.name} className="flex items-start gap-3 py-1">
            <Disclosure className="min-w-0 flex-1">
              <Disclosure.Heading>
                <Disclosure.Trigger className="flex min-h-8 w-full items-center gap-2 text-start">
                  <span className="truncate" title={tool.name}>
                    {tool.name}
                  </span>
                  <Disclosure.Indicator />
                </Disclosure.Trigger>
              </Disclosure.Heading>
              <Disclosure.Content>
                <Disclosure.Body>
                  <ScrollShadow tabIndex={0} role="region" aria-label={tool.name} className="max-h-40">
                    {tool.description || tool.name}
                  </ScrollShadow>
                  {tool.name === "LSP" && tool.enabled && <LanguageServerTest key={cwd} cwd={cwd} />}
                </Disclosure.Body>
              </Disclosure.Content>
            </Disclosure>
            <Toggle
              name={"Enable tool " + tool.name}
              enabled={tool.enabled}
              busy={busy}
              change={(enabled) => load({ action: "tool", name: tool.name, enabled })}
            />
          </div>
        ))}
        {data && !tools.length && <p>No matching built-in tools</p>}
      </section>
      {adding && (
        <ServerForm
          save={load}
          busy={busy}
          error={error}
          cancel={() => {
            setAdding(false);
            setError("");
            if (!data) void load();
          }}
        />
      )}
    </>
  );
}
