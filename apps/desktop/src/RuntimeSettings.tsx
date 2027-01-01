import { ArrowsRotateRight, PlugConnection, Sliders } from "@gravity-ui/icons";
import { permissionModes, permissionLabel } from "./permissionModes";
import { useEffect, useState } from "react";
import type { Selection } from "react-aria-components";
import { ActionBar, DataGrid, type DataGridColumn, InlineSelect, Loader, Segment } from "@heroui-pro/react";
import {
  Button,
  Chip,
  SearchField,
  ListBox,
  TextArea,
  Form,
  Input,
  Label,
  TextField,
  FieldError,
} from "@heroui/react";
import { request } from "./api";

interface Diagnostics {
  directTrust: boolean;
  userMode: string;
  style: string;
  styles: string[];
  ruleTools: string[];
  ruleRevision: string;
  rules?: Rule[];
  hooks?: HookSummary[];
  trusted: boolean;
  remote: boolean;
  mode: string;
  cap: number;
  guard: boolean;
  chains: Record<string, number>;
  memories: string[];
}

type Rule = { name: string; kind: string; removable: boolean };
type HookSummary = { event: string; kind: string; project: boolean; blocked: boolean };

// Group only the redacted summaries. Identical labels can represent different commands.
function counted<T extends object>(items: T[]) {
  const groups = new Map<string, T & { id: string; count: number }>();
  for (const item of items) {
    const id = JSON.stringify(item);
    const group = groups.get(id);
    if (group) group.count++;
    else groups.set(id, { ...item, id, count: 1 });
  }
  return Array.from(groups.values());
}

function Policy({ data, refresh }: { data: Diagnostics; refresh: () => void }) {
  const [filter, setFilter] = useState("");
  const [selected, setSelected] = useState<Selection>(new Set());
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [change, setChange] = useState<"ask" | "deny" | "remove">();
  const rules = data.rules ?? [];
  const hooks = data.hooks ?? [];
  const rows = data.ruleTools
    .map((name) => {
      const matches = rules.filter((rule) => rule.name === name);
      return {
        name,
        user: matches
          .filter((rule) => rule.removable)
          .map((rule) => rule.kind)
          .join(", "),
        other:
          matches
            .filter((rule) => !rule.removable)
            .map((rule) => rule.kind)
            .join(", ") || "—",
      };
    })
    .filter((row) => row.name.toLowerCase().includes(filter.trim().toLowerCase()));
  const protectedRules = rules.filter((rule) => !data.ruleTools.includes(rule.name));
  const chosen = rows.filter((row) => selected === "all" || selected.has(row.name));
  const tools = chosen
    .filter((row) => (change === "remove" ? !!row.user : row.user !== change))
    .map((row) => row.name);
  const columns: DataGridColumn<(typeof rows)[number]>[] = [
    { id: "name", header: "Tool", accessorKey: "name", isRowHeader: true },
    {
      id: "user",
      header: "Your rule",
      accessorKey: "user",
      cell: ({ user }) =>
        user ? (
          <Chip size="sm" color={user.includes("deny") ? "danger" : "default"}>
            {user}
          </Chip>
        ) : (
          "Default"
        ),
    },
    { id: "other", header: "Other rules", accessorKey: "other" },
  ];
  async function confirm() {
    if (!change || pending || !tools.length) return;
    setPending(true);
    setError("");
    try {
      await request(
        "/api/diagnostics/rule",
        { tools, kind: change, confirmed: true, revision: data.ruleRevision },
        8000,
      );
      refresh();
    } catch (e) {
      setError(String(e));
      setPending(false);
    }
  }
  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3>Permission rules</h3>
        <Button size="sm" variant="secondary" isDisabled={pending} onPress={refresh}>
          <ArrowsRotateRight aria-hidden />
          Reload rules and hooks
        </Button>
      </div>
      <p>Applies to all projects next turn. Deny takes priority. Trust or Allow can override Ask.</p>
      {data.mode === "bypassPermissions" && <p role="alert">The current mode skips permission checks.</p>}
      {error && <p role="alert">{error}</p>}
      {!data.ruleRevision ? (
        <p>User rules are unavailable. Check the Conduit settings file.</p>
      ) : change ? (
        <>
          <p role="status">
            {change === "remove"
              ? "Remove your Ask and Deny rules"
              : "Replace your Ask and Deny rules with " + change}{" "}
            for {tools.length} {tools.length === 1 ? "tool" : "tools"} across all projects?
          </p>
          <p className="max-h-40 overflow-auto">{tools.join(", ")}</p>
          <p>Allow, conditional and project rules stay unchanged.</p>
          <div className="flex gap-2">
            <Button variant="secondary" isDisabled={pending} onPress={() => setChange(undefined)}>
              Cancel
            </Button>
            <Button isPending={pending} onPress={() => void confirm()}>
              {change === "remove" ? "Confirm removal" : "Confirm rules"}
            </Button>
          </div>
        </>
      ) : (
        <>
          <SearchField
            aria-label="Filter tools"
            value={filter}
            onChange={(value) => {
              setFilter(value);
              setSelected(new Set());
            }}
          >
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input placeholder="Filter tools" />
              <SearchField.ClearButton aria-label="Clear tool filter" />
            </SearchField.Group>
          </SearchField>
          {rows.length ? (
            <DataGrid
              showSelectionCheckboxes
              stickyHeader
              scrollContainerClassName="max-h-52 overflow-y-auto"
              aria-label="Tool permissions"
              columns={columns}
              data={rows}
              getRowId={(row) => row.name}
              selectedKeys={selected}
              selectionMode="multiple"
              onSelectionChange={setSelected}
            />
          ) : (
            <p role="status">No matching tools.</p>
          )}
          <div className="overflow-x-auto [&>[data-slot=action-bar]]:static">
            <ActionBar aria-label="Rule actions" isOpen={chosen.length > 0}>
              <ActionBar.Prefix>
                <span aria-live="polite">{chosen.length} selected</span>
              </ActionBar.Prefix>
              <ActionBar.Content>
                <Button
                  size="sm"
                  variant="ghost"
                  isDisabled={chosen.every((row) => row.user === "ask")}
                  onPress={() => setChange("ask")}
                >
                  Ask
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  isDisabled={chosen.every((row) => row.user === "deny")}
                  onPress={() => setChange("deny")}
                >
                  Deny
                </Button>
                <Button
                  size="sm"
                  variant="danger-soft"
                  isDisabled={!chosen.some((row) => row.user)}
                  onPress={() => setChange("remove")}
                >
                  Remove
                </Button>
              </ActionBar.Content>
              <ActionBar.Suffix>
                <Button size="sm" variant="ghost" onPress={() => setSelected(new Set())}>
                  Clear selection
                </Button>
              </ActionBar.Suffix>
            </ActionBar>
          </div>
        </>
      )}
      {protectedRules.length > 0 && (
        <>
          <h3>Read-only rules</h3>
          <DataGrid
            aria-label="Read-only rules"
            data={counted(protectedRules)}
            getRowId={(row) => row.id}
            columns={[
              { id: "name", header: "Tool", accessorKey: "name", isRowHeader: true },
              {
                id: "kind",
                header: "Rule",
                accessorKey: "kind",
                cell: ({ kind }) => <Chip size="sm">{kind}</Chip>,
              },
              { id: "count", header: "Count", accessorKey: "count" },
            ]}
          />
        </>
      )}
      <h3>Configured hooks · {hooks.length}</h3>
      {hooks.length > 0 && (
        <>
          <p>Hook arguments and rule patterns stay private. Project hooks require trust.</p>
          <DataGrid
            aria-label="Configured hooks"
            data={counted(hooks)}
            getRowId={(row) => row.id}
            columns={[
              { id: "event", header: "Event", accessorKey: "event", isRowHeader: true },
              { id: "kind", header: "Handler", accessorKey: "kind" },
              {
                id: "scope",
                header: "Scope",
                cell: ({ project, blocked }) => (
                  <Chip size="sm" color={blocked ? "warning" : "default"}>
                    {project ? "Project" : "User"}
                    {blocked ? " · Blocked by trust" : ""}
                  </Chip>
                ),
              },
              { id: "count", header: "Count", accessorKey: "count" },
            ]}
          />
        </>
      )}
    </>
  );
}

function Memory({ query, files }: { query: string; files: string[] }) {
  const [note, setNote] = useState("");
  const [body, setBody] = useState<string>();
  const [draft, setDraft] = useState("");
  const [editing, setEditing] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [filter, setFilter] = useState("");
  const path = "/api/memory/note" + query + "&name=" + encodeURIComponent(note);
  useEffect(() => {
    if (!note) return;
    const ctl = new AbortController();
    setBody(undefined);
    setError("");
    setEditing(false);
    request<{ text: string }>(path, undefined, 8000, ctl.signal)
      .then((r) => {
        if (!ctl.signal.aborted) setBody(r.text);
      })
      .catch((e) => {
        if (!ctl.signal.aborted) setError(String(e));
      });
    return () => ctl.abort();
  }, [note, path]);
  async function saveNote() {
    if (body === undefined || pending) return;
    setPending(true);
    setError("");
    try {
      await request(path, { text: draft, expected: body, confirmed: true }, 8000);
      setBody(draft);
      setEditing(false);
    } catch (e) {
      setError(String(e));
    } finally {
      setPending(false);
    }
  }
  if (note)
    return (
      <>
        <div className="flex flex-wrap gap-2">
          {!editing && (
            <Button variant="ghost" onPress={() => setNote("")}>
              Back to memory
            </Button>
          )}
          {body !== undefined && !editing && (
            <Button
              variant="secondary"
              onPress={() => {
                setDraft(body);
                setEditing(true);
              }}
            >
              Edit note
            </Button>
          )}
          {editing && (
            <>
              <Button
                variant="secondary"
                isDisabled={pending}
                onPress={() => {
                  setEditing(false);
                  setError("");
                }}
              >
                Discard edits
              </Button>
              <Button isDisabled={draft === body} isPending={pending} onPress={() => void saveNote()}>
                Save note
              </Button>
            </>
          )}
        </div>
        <h3 className="wrap-anywhere">{note}</h3>
        {error && <p role="alert">{error}</p>}
        {editing ? (
          <TextArea
            aria-label="Markdown note"
            rows={12}
            disabled={pending}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
          />
        ) : body !== undefined ? (
          <pre className="whitespace-pre-wrap wrap-anywhere text-sm">{body}</pre>
        ) : (
          !error && <Loader label="Reading note" />
        )}
      </>
    );
  if (!files.length) return <p>No Markdown notes for this project yet.</p>;
  return (
    <>
      <TextField value={filter} onChange={setFilter}>
        <Label>Filter notes</Label>
        <Input />
      </TextField>
      {files
        .filter((f) => f.toLowerCase().includes(filter.toLowerCase()))
        .map((f) => (
          <Button
            key={f}
            variant="ghost"
            className="justify-start"
            onPress={() => {
              setBody("");
              setNote(f);
            }}
          >
            {f}
          </Button>
        ))}
    </>
  );
}

export function RuntimeSettings({
  initialTab,
  cwd,
  tools,
  roles,
}: {
  cwd: string;
  initialTab?: string;
  tools?: () => void;
  roles: () => void;
}) {
  const [data, setData] = useState<Diagnostics>();
  const [version, reload] = useState(0);
  const [tab, setTab] = useState(initialTab ?? "status");
  const [cap, setCap] = useState("");
  const [guard, setGuard] = useState(true);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const [saving, setSaving] = useState(false);
  const query = "?cwd=" + encodeURIComponent(cwd);
  const path = "/api/diagnostics" + query;
  useEffect(() => {
    const ctl = new AbortController();
    setData(undefined);
    setError("");
    setSaved(false);
    request<Diagnostics>(path, undefined, 8000, ctl.signal)
      .then((d) => {
        if (ctl.signal.aborted) return;
        setData(d);
        setCap(String(d.cap));
        setGuard(d.guard);
      })
      .catch((e) => {
        if (!ctl.signal.aborted) setError(String(e));
      });
    return () => ctl.abort();
  }, [path, version]);
  async function save() {
    setSaving(true);
    setSaved(false);
    setError("");
    try {
      const result = await request<Diagnostics>(path, { cap: Number(cap), guard });
      setData(result);
      setSaved(true);
    } catch (e) {
      setError(String(e));
    } finally {
      setSaving(false);
    }
  }
  return (
    <div className="grid gap-4 text-sm">
      <Segment
        aria-label="Runtime views"
        size="sm"
        selectedKey={tab}
        onSelectionChange={(k) => setTab(String(k))}
      >
        <Segment.Item id="status">Status</Segment.Item>
        <Segment.Item id="policy">Rules</Segment.Item>
        <Segment.Item id="memory">Memory</Segment.Item>
        <Segment.Item id="auto">Automation</Segment.Item>
      </Segment>
      {error && <p role="alert">{error}</p>}
      {!data ? (
        !error && <Loader label="Reading configuration" />
      ) : tab === "policy" ? (
        <>
          {data.ruleRevision && (
            <Preference
              key={"mode" + version}
              data={data}
              kind="mode"
              query={query}
              refresh={() => reload((v) => v + 1)}
            />
          )}
          <Policy data={data} refresh={() => reload((v) => v + 1)} />
        </>
      ) : tab === "memory" ? (
        <Memory files={data.memories} query={query} />
      ) : tab === "auto" ? (
        <Form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <p>User settings apply to all projects on the next request.</p>
          <TextField
            isRequired
            isDisabled={saving}
            value={cap}
            onChange={(v) => {
              setCap(v);
              setSaved(false);
            }}
            validate={(v) => (/^\d+$/.test(v) && Number(v) <= 10000000 ? true : "Enter 0 to 10,000,000")}
          >
            <Label>Auto-compaction trigger cap in tokens</Label>
            <Input inputMode="numeric" />
            <FieldError />
          </TextField>
          <p>Use 0 for the model’s own threshold. A lower cap compacts earlier.</p>
          <Segment
            aria-label="Repetition guard"
            isDisabled={saving}
            selectedKey={guard ? "on" : "off"}
            onSelectionChange={(k) => {
              setGuard(k === "on");
              setSaved(false);
            }}
          >
            <Segment.Item id="on">Stop repetitions</Segment.Item>
            <Segment.Item id="off">Off</Segment.Item>
          </Segment>
          <Button type="submit" isPending={saving}>
            Save automation
          </Button>
          {saved && <p role="status">Automation saved</p>}
        </Form>
      ) : (
        <>
          <dl className="grid grid-cols-[auto_1fr] gap-3">
            <dt>Project</dt>
            <dd className="wrap-anywhere">{cwd}</dd>
            <dt>Project trust</dt>
            <dd>{data.trusted ? "Trusted" : "Untrusted"}</dd>
            <dt>Permissions</dt>
            <dd>{permissionLabel(data.mode)}</dd>
            <dt>Sessions</dt>
            <dd>{data.remote ? "PostgreSQL" : "Local"}</dd>
            <dt>Memory files</dt>
            <dd>{data.memories.length}</dd>
            <dt>Compaction cap</dt>
            <dd>{data.cap ? data.cap.toLocaleString() : "Model threshold"}</dd>
            <dt>Repetition guard</dt>
            <dd>{data.guard ? "On" : "Off"}</dd>
          </dl>
          <Trust key={version} data={data} cwd={cwd} refresh={() => reload((v) => v + 1)} />
          <Preference
            key={"style" + version}
            data={data}
            kind="style"
            query={query}
            refresh={() => reload((v) => v + 1)}
          />
          {Object.entries(data.chains).map(([role, count]) => (
            <p key={role}>
              {role} · {count} configured fallback entries
            </p>
          ))}
          <div className="flex flex-wrap gap-2">
            <Button size="sm" onPress={roles} variant="secondary">
              <Sliders aria-hidden /> Edit model roles
            </Button>
            {tools && (
              <Button size="sm" onPress={tools} variant="secondary">
                <PlugConnection aria-hidden /> Tools and MCP
              </Button>
            )}
          </div>
        </>
      )}
    </div>
  );
}

function Preference({
  data,
  kind,
  query,
  refresh,
}: {
  data: Diagnostics;
  kind: "mode" | "style";
  query: string;
  refresh: () => void;
}) {
  const current = kind === "mode" ? data.userMode : data.style;
  const [next, setNext] = useState(current);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const label = kind === "mode" ? "Default permissions" : "Output style";
  const mode = kind === "mode" ? permissionModes.find((m) => m.id === next) : undefined;
  async function save() {
    setBusy(true);
    setError("");
    try {
      await request("/api/diagnostics/preference" + query, {
        kind,
        value: next,
        revision: data.ruleRevision,
        confirmed: true,
      });
      refresh();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="grid gap-2">
      {kind === "mode" ? (
        <>
          <h3>{label}</h3>
          <div className="overflow-x-auto">
            <Segment
              aria-label={label}
              aria-describedby="permission-description"
              selectedKey={mode?.id ?? null}
              onSelectionChange={(key) => setNext(String(key))}
              isDisabled={busy}
              size="sm"
              className="w-full min-w-max"
            >
              {permissionModes.map((item) => (
                <Segment.Item key={item.id} id={item.id}>
                  {item.label}
                </Segment.Item>
              ))}
            </Segment>
          </div>
          <p id="permission-description" aria-live="polite">
            {mode?.description ?? "A custom permission mode is configured. Select a mode to replace it."}
          </p>
          {data.mode !== current && <p>Active in this project · {permissionLabel(data.mode)}</p>}
        </>
      ) : data.styles.length > 0 &&
        data.styles.length <= 4 &&
        data.styles.includes(next) &&
        data.styles.every((name) => name.length <= 14) ? (
        <>
          <h3>{label}</h3>
          <div className="overflow-x-auto">
            <Segment
              aria-label={label}
              selectedKey={next}
              onSelectionChange={(key) => setNext(String(key))}
              isDisabled={busy}
              size="sm"
              className="min-w-max"
            >
              {data.styles.map((name) => (
                <Segment.Item key={name} id={name}>
                  {name === "default" ? "Default" : name}
                </Segment.Item>
              ))}
            </Segment>
          </div>
        </>
      ) : (
        <InlineSelect
          className="w-full max-w-xs"
          aria-label={label}
          value={next}
          isDisabled={busy}
          onChange={(k) => {
            if (k) setNext(String(k));
          }}
        >
          <Label>{label}</Label>
          <InlineSelect.Trigger className="w-full justify-between">
            <InlineSelect.Value className="min-w-0 flex-1 truncate text-foreground" />
            <InlineSelect.Indicator />
          </InlineSelect.Trigger>
          <InlineSelect.Popover placement="bottom start">
            <ListBox>
              {data.styles.map((name) => (
                <ListBox.Item key={name} id={name} textValue={name}>
                  {name}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </InlineSelect.Popover>
        </InlineSelect>
      )}
      {next !== current && (
        <>
          <p>
            Apply {mode?.label ?? next} to all projects on the next turn? Project settings take precedence.
          </p>
          {mode?.id.startsWith("acceptEdits") && (
            <p role="alert">This changes when Conduit can edit files without asking first.</p>
          )}
          <div className="flex gap-2">
            <Button size="sm" variant="ghost" isDisabled={busy} onPress={() => setNext(current)}>
              Cancel
            </Button>
            <Button size="sm" isPending={busy} onPress={() => void save()}>
              Save {label.toLowerCase()}
            </Button>
          </div>
        </>
      )}
      {error && <p role="alert">{error}</p>}
    </div>
  );
}

function Trust({ cwd, data, refresh }: { cwd: string; data: Diagnostics; refresh: () => void }) {
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (data.trusted && !data.directTrust)
    return <p>Trust comes from an ancestor, imported setting or the runtime environment.</p>;
  const label = data.directTrust ? "Remove project trust" : "Trust this project";
  async function change() {
    setBusy(true);
    try {
      await request("/api/diagnostics/preference?cwd=" + encodeURIComponent(cwd), {
        kind: data.directTrust ? "untrust" : "trust",
        value: cwd,
        confirmed: true,
      });
      refresh();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }
  if (!confirm)
    return (
      <Button variant="secondary" onPress={() => setConfirm(true)}>
        {label}
      </Button>
    );
  return (
    <div className="grid gap-2">
      <p className="wrap-anywhere">
        {label} for {cwd} and its subfolders?
      </p>
      <p>
        {data.directTrust
          ? "Running tasks continue. Trust inherited from another folder or imported settings can still apply."
          : "Only trust code you know. Project hooks can execute commands on your computer. This also affects the CLI."}
      </p>
      {error && <p role="alert">{error}</p>}
      <div className="flex gap-2">
        <Button variant="ghost" isDisabled={busy} onPress={() => setConfirm(false)}>
          Cancel
        </Button>
        <Button isPending={busy} onPress={() => void change()}>
          Confirm {data.directTrust ? "removal" : "trust"}
        </Button>
      </div>
    </div>
  );
}
