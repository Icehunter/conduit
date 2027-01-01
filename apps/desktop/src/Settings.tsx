import { AnimatePresence } from "motion/react";
import { Reveal } from "./workspaceMotion";
import Connections from "./Connections";
import ToolPanel from "./ToolPanel";
import { RuntimeSettings } from "./RuntimeSettings";
import { useEffect, useRef, useState } from "react";
import { Accordion, Button, Chip, Kbd, Modal, SearchField, Spinner, Tooltip } from "@heroui/react";
import { Segment } from "@heroui-pro/react";
import {
  Xmark,
  Gear,
  ArrowRightFromSquare,
  TrashBin,
  ArrowLeft,
  Check,
  ChevronRight,
  Person,
  Keyboard,
  Palette,
  Plus,
  Wrench,
  Sun,
  Moon,
  Sliders,
  PlugWire,
  Link,
} from "@gravity-ui/icons";
import { request } from "./api";
import { ModelList } from "./ModelPicker";
import type { Model } from "./useChat";
import type { SetupGate } from "./types";
import Onboarding from "./Onboarding";
import { version } from "../package.json";

const navItem = "flex-1 px-1 md:w-full md:flex-none md:justify-start md:px-3";
const settingRow = "flex w-full flex-wrap items-center justify-between gap-2 py-3 wrap-anywhere md:gap-4";
const detail = "mt-1 block text-xs font-normal";

const pages = [
  { id: "account", label: "Account", icon: Person, hint: "Profile, subscription and linked accounts" },
  {
    id: "providers",
    label: "Providers",
    icon: PlugWire,
    hint: "Connect Claude, Anthropic or an OpenAI-compatible endpoint",
  },
  {
    id: "connections",
    label: "Connections",
    icon: Link,
    hint: "Use GitHub, GitLab and Gitea accounts across projects in Code Review.",
  },
  {
    id: "roles",
    label: "Model roles",
    icon: Sliders,
    hint: "Choose which models Conduit uses for each task",
  },
  { id: "appearance", label: "Appearance", icon: Palette, hint: "Theme and text size" },
  {
    id: "runtime",
    label: "Runtime",
    icon: Gear,
    hint: "Status, permission rules, project memory and automation",
  },
  {
    id: "tools",
    label: "Tools",
    icon: Wrench,
    hint: "Manage MCP servers, tools and extensions for this project",
  },
  { id: "keys", label: "Keyboard shortcuts", icon: Keyboard, hint: "Navigate chats and settings" },
] as const;
export type Page = (typeof pages)[number]["id"];
const searchTerms: Record<Page, string> = {
  account: "profile email organization",
  providers: "api key login logout sign in disconnect remove ollama lm studio",
  connections: "oauth connector repository access token self-hosted server",
  roles: "routing main background planning implementation review council fallback",
  appearance: "light dark font zoom",
  tools: "integrations skills agents plugins",
  keys: "hotkeys keybindings quick actions",
  runtime: "diagnostics",
};
const runtimeViews = [
  { id: "policy", label: "Rules", terms: "permissions hooks ask deny allow standard plan edits" },
  { id: "memory", label: "Memory", terms: "notes instructions" },
  { id: "auto", label: "Automation", terms: "compaction cap tokens repetition guard" },
  { id: "status", label: "Status", terms: "diagnostics trust output style sessions postgresql" },
];
interface Role {
  id: string;
  label: string;
  description: string;
  providers: string[];
  multiple: boolean;
}
interface ProviderGroup {
  name: string;
  providers: string[];
  account?: string;
  managed?: boolean;
}
interface Routing {
  groups: ProviderGroup[];
  models: Model[];
  roles: Role[];
}
interface Account {
  key: string;
  display_name?: string;
  email?: string;
  kind?: string;
  subscription_type?: string;
  organization_name?: string;
}
type Profile = { accounts: Account[]; active: string; display_name: string };
interface Props {
  runtimeTab?: string;
  page: Page;
  change: (p: Page) => void;
  close: () => void;
  cwd: string;
  gate: SetupGate;
  dark: boolean;
  toggleTheme: () => void;
  size: string;
  setSize: (v: string) => void;
  onRefresh: () => void;
  changed: () => void;
}
export function Settings({
  runtimeTab,
  page,
  change,
  close,
  cwd,
  gate,
  dark,
  toggleTheme,
  size,
  setSize,
  onRefresh,
  changed,
}: Props) {
  const [query, setQuery] = useState("");
  const [data, setData] = useState<Routing>();
  const [profile, setProfile] = useState<Profile>();
  const [removing, setRemoving] = useState<ProviderGroup>();
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<Role>();
  const [selected, setSelected] = useState<string[]>([]);
  const [setup, setSetup] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState("");
  const [revision, setRevision] = useState(0);
  const [runtimeView, setRuntimeView] = useState({ tab: runtimeTab, visit: 0 });
  const search = useRef<HTMLInputElement>(null);
  const destinations = useRef<HTMLDivElement>(null);
  const activePage = useRef<HTMLButtonElement>(null);
  const last = useRef<string | null>(null);
  const current = pages.find((p) => p.id === page)!;
  const terms = query.toLowerCase().trim().split(/\s+/);
  const matches = (text: string) => terms.every((term) => text.toLowerCase().includes(term));
  const runtimeMatch = !matches("runtime")
    ? runtimeViews.find((view) => matches("runtime " + view.label + " " + view.terms))
    : undefined;
  const visible = pages.filter(
    (p) => (p.id === "runtime" && runtimeMatch) || matches([p.label, p.hint, searchTerms[p.id]].join(" ")),
  );
  useEffect(() => {
    let active = true;
    setError("");
    Promise.all([
      request<Routing>("/api/routing?cwd=" + encodeURIComponent(cwd)),
      request<Profile>("/api/settings"),
    ])
      .then(([r, p]) => {
        if (active) {
          setData(r);
          setProfile(p);
        }
      })
      .catch((e) => {
        if (active) setError(String(e));
      });
    return () => {
      active = false;
    };
  }, [cwd, revision]);
  useEffect(() => {
    if (setup || editing) return;
    const target = last.current ? document.getElementById(last.current) : null;
    if (target?.isConnected) target.focus();
    else activePage.current?.focus();
    last.current = null;
  }, [setup, editing, page, runtimeView]);
  function back() {
    if (saving) return;
    if (editing) {
      setEditing(undefined);
      setSaveError("");
      return;
    }
    if (query) {
      setQuery("");
      return;
    }
    close();
  }
  function navigate(p: Page) {
    if (saving) return;
    last.current = null;
    setEditing(undefined);
    setSaveError("");
    setNotice("");
    setQuery("");
    if (p === "runtime" && runtimeMatch) {
      setRuntimeView((view) => ({ tab: runtimeMatch.id, visit: view.visit + 1 }));
    }
    if (page === p) activePage.current?.focus();
    change(p);
  }
  async function save(providers: string[]) {
    if (!editing || saving) return;
    setSaving(true);
    setSaveError("");
    try {
      const next = await request<Routing>("/api/routing", { cwd, role: editing.id, providers });
      setData(next);
      setNotice(editing.label + " updated");
      changed();
      setEditing(undefined);
    } catch (e) {
      setSaveError(String(e));
    } finally {
      setSaving(false);
    }
  }
  async function removeProvider(group: ProviderGroup) {
    if (saving) return;
    setSaving(true);
    setSaveError("");
    try {
      await request<void>("/api/providers/remove", {
        cwd,
        providers: group.providers,
        disconnectAccount: group.account,
      });
      setRemoving(undefined);
      setNotice(group.account ? "Account disconnected" : "Provider removed");
      setRevision((n) => n + 1);
      onRefresh();
      changed();
      requestAnimationFrame(() => document.getElementById("add-provider")?.focus());
    } catch (e) {
      setSaveError(String(e));
    } finally {
      setSaving(false);
    }
  }
  const affected =
    data?.roles
      .filter((role) => role.providers.some((key) => removing?.providers.includes(key)))
      .map((role) => role.label) || [];
  const modelName = (key: string) => {
    const entry = data?.models.find((m) => m.provider === key);
    if (!entry) return key;
    return data?.models.some((m) => m.provider !== key && m.label === entry.label)
      ? entry.label + " · " + entry.group
      : entry.label;
  };
  const add = (
    <Button
      size="sm"
      id="add-provider"
      onPress={() => {
        last.current = "add-provider";
        setSetup(true);
        setNotice("");
      }}
    >
      <Plus />
      Add provider
    </Button>
  );
  useEffect(() => {
    if (setup || removing) return;
    function esc(e: KeyboardEvent) {
      if (e.isComposing || e.defaultPrevented) return;
      // A portalled child dialog owns its own shortcuts and Escape.
      if (
        e.target instanceof Element &&
        e.target.closest('[role="dialog"]') !== destinations.current?.closest('[role="dialog"]')
      )
        return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "f" && !e.altKey && !e.shiftKey) {
        e.preventDefault();
        search.current?.focus();
        search.current?.select();
      } else if (e.key === "Escape") {
        e.preventDefault();
        back();
      }
    }
    document.addEventListener("keydown", esc);
    return () => document.removeEventListener("keydown", esc);
  });
  return (
    <Modal.Backdrop
      isOpen
      variant="blur"
      isDismissable={!saving && !setup && !removing}
      isKeyboardDismissDisabled
      onOpenChange={(isOpen) => {
        if (!isOpen && !saving) close();
      }}
    >
      <Modal.Container placement="center" size="lg">
        <Modal.Dialog
          className="h-full max-h-[42rem] max-w-5xl overflow-hidden bg-background p-0"
          aria-label="Settings"
        >
          {!setup && (
            <Button
              slot="close"
              variant="ghost"
              isIconOnly
              size="sm"
              className="absolute end-3 top-3 z-10"
              aria-label="Close settings"
              isDisabled={saving}
            >
              <Xmark />
            </Button>
          )}
          {setup ? (
            <div className="flex flex-1 overflow-auto p-4">
              <Onboarding
                parseError={gate.parseError}
                onBack={() => setSetup(false)}
                onFinished={() => {
                  setSetup(false);
                  onRefresh();
                  changed();
                  setRevision((n) => n + 1);
                  setNotice("Provider connected");
                }}
              />
            </div>
          ) : (
            <div className="grid min-h-0 flex-1 grid-rows-[auto_1fr] md:grid-cols-[auto_1fr] md:grid-rows-1">
              <nav
                aria-label="Settings"
                className="grid grid-cols-[auto_1fr_2rem] items-center gap-2 overflow-auto bg-surface-secondary px-4 py-3 md:flex md:w-64 md:flex-col md:items-stretch md:gap-5 md:py-6"
              >
                <Modal.Heading>Settings</Modal.Heading>
                <SearchField
                  aria-label="Search settings"
                  fullWidth
                  value={query}
                  onChange={setQuery}
                  onSubmit={() => visible[0] && navigate(visible[0].id)}
                >
                  <SearchField.Group>
                    <SearchField.SearchIcon />
                    <SearchField.Input
                      className="min-w-0 w-full placeholder:text-foreground"
                      ref={search}
                      placeholder="Search settings"
                      onKeyDown={(event) => {
                        if (event.key !== "ArrowDown" || event.nativeEvent.isComposing) return;
                        const first = destinations.current?.querySelector<HTMLButtonElement>("button");
                        if (first) {
                          event.preventDefault();
                          first.focus();
                        }
                      }}
                    />
                    <SearchField.ClearButton aria-label="Clear search" />
                  </SearchField.Group>
                </SearchField>
                <div
                  ref={destinations}
                  className="col-span-full flex gap-1 overflow-x-auto md:grid md:overflow-visible"
                >
                  {visible.map((p) => (
                    <Button
                      variant={p.id === page ? "tertiary" : "ghost"}
                      size="sm"
                      className={navItem}
                      key={p.id}
                      ref={p.id === page ? activePage : undefined}
                      aria-label={
                        p.id === "runtime" && runtimeMatch ? p.label + " · " + runtimeMatch.label : p.label
                      }
                      aria-current={p.id === page ? "page" : undefined}
                      onPress={() => navigate(p.id)}
                    >
                      <p.icon />
                      <span className={p.id === page ? "hidden sm:block" : "hidden md:block"}>
                        {p.label}
                        {p.id === "runtime" && runtimeMatch && " · " + runtimeMatch.label}
                      </span>
                    </Button>
                  ))}
                  {!visible.length && (
                    <p role="status" className="p-2">
                      No matching settings
                    </p>
                  )}
                </div>
                <small className="mt-auto hidden px-2 text-xs md:block">Conduit Code · v{version}</small>
              </nav>
              <section
                className="min-w-0 overflow-auto p-4 md:px-8 md:py-7"
                key={editing?.id || page}
                aria-label={current.label}
                tabIndex={page === "keys" ? 0 : undefined}
              >
                <div className={`flex flex-col ${editing ? "h-full" : "min-h-full"}`}>
                  {editing && (
                    <Button
                      size="sm"
                      variant="ghost"
                      className="mb-2 self-start"
                      onPress={back}
                      isDisabled={saving}
                    >
                      <ArrowLeft />
                      Model roles
                    </Button>
                  )}
                  <header className="mb-5 md:pe-8">
                    <h2 className="mb-1 text-xl font-semibold">{editing?.label || current.label}</h2>
                    <p className="text-sm">{editing?.description || current.hint}</p>
                  </header>
                  {!removing && saveError && <p role="alert">{saveError}</p>}
                  {error && (
                    <div role="alert" className={settingRow}>
                      <span>{error}</span>
                      <Button size="sm" onPress={() => setRevision((n) => n + 1)}>
                        Retry
                      </Button>
                    </div>
                  )}
                  <div className="mb-3 empty:mb-0" role="status">
                    {notice}
                  </div>
                  {page === "connections" ? (
                    <Connections />
                  ) : page === "tools" ? (
                    <ToolPanel key={cwd} cwd={cwd} />
                  ) : page === "runtime" ? (
                    <RuntimeSettings
                      initialTab={runtimeView.tab}
                      key={runtimeView.visit + ":" + cwd}
                      cwd={cwd}
                      tools={() => navigate("tools")}
                      roles={() => navigate("roles")}
                    />
                  ) : page === "appearance" ? (
                    <>
                      <div className={settingRow}>
                        <span>Theme</span>
                        <Segment
                          size="sm"
                          aria-label="Theme"
                          selectedKey={dark ? "dark" : "light"}
                          onSelectionChange={(key) => {
                            if ((key === "dark") !== dark) toggleTheme();
                          }}
                        >
                          <Segment.Item id="light" className="text-foreground">
                            <Sun />
                            Light
                          </Segment.Item>
                          <Segment.Item id="dark" className="text-foreground">
                            <Moon />
                            Dark
                          </Segment.Item>
                        </Segment>
                      </div>
                      <div className={settingRow}>
                        <span>Text size</span>
                        <Segment
                          size="sm"
                          aria-label="Text size"
                          selectedKey={size}
                          onSelectionChange={(key) => setSize(String(key))}
                        >
                          {["100", "112", "125"].map((v) => (
                            <Segment.Item id={v} key={v} className="text-foreground">
                              {v}%
                            </Segment.Item>
                          ))}
                        </Segment>
                      </div>
                    </>
                  ) : page === "keys" ? (
                    [
                      ["Quick actions", "⌘ / Ctrl + K"],
                      ["Back / forward", "⌘ / Ctrl + [ / ]"],
                      ["Toggle chat history", "⌘ / Ctrl + B"],
                      ["Resize focused sidebar divider", "← / →"],
                      ["Interactive terminal", "Ctrl + `"],
                      ["Project files", "⌘ / Ctrl + Shift + E"],
                      ["Toggle context", "⌘ / Ctrl + Shift + B"],
                      ["Open settings", "⌘ / Ctrl + ,"],
                      ["Search while settings are open", "⌘ / Ctrl + F"],
                      ["New chat", "⌘ / Ctrl + N"],
                      ["Model roles", "⌘ / Ctrl + Shift + M"],
                      ["Back or close", "Esc"],
                      ["Send message", "Enter"],
                      ["New line", "Shift + Enter"],
                      ["Recall prompt or restore draft", "↑ / ↓"],
                      ["Queue while running", "Enter"],
                    ].map(([action, key]) => (
                      <div key={action} className={settingRow}>
                        {action}
                        <Kbd>
                          <Kbd.Content className="text-foreground">{key}</Kbd.Content>
                        </Kbd>
                      </div>
                    ))
                  ) : !profile || !data ? (
                    !error && <Spinner aria-label="Loading settings" />
                  ) : page === "account" ? (
                    <>
                      {profile.accounts.map((a) => (
                        <div className={settingRow} key={a.key}>
                          <span>
                            {a.display_name || a.email || a.kind}
                            <small className={detail}>
                              {[a.email, a.organization_name, a.subscription_type]
                                .filter(Boolean)
                                .join(" · ")}
                            </small>
                          </span>
                          {a.key === profile.active && (
                            <Chip size="sm" color="success">
                              Active
                            </Chip>
                          )}
                        </div>
                      ))}
                      {!profile.accounts.length && (
                        <div className={settingRow}>{gate.displayName || "Using configured providers"}</div>
                      )}
                      <Button
                        size="sm"
                        variant="secondary"
                        className="mt-3 w-full justify-start"
                        onPress={() => navigate("providers")}
                      >
                        <PlugWire /> Manage providers <ChevronRight className="ms-auto" />
                      </Button>
                    </>
                  ) : page === "providers" ? (
                    <>
                      <div className={settingRow}>
                        <strong>Connected providers</strong>
                        {add}
                      </div>
                      <AnimatePresence initial={false}>
                        {data.groups?.map((group) => (
                          <Reveal
                            className="grid grid-cols-[minmax(0,1fr)_2rem] items-start gap-2 border-t border-separator"
                            key={group.providers[0]}
                          >
                            <Accordion className="min-w-0">
                              <Accordion.Item>
                                <Accordion.Heading>
                                  <Accordion.Trigger className="grid w-full grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-3 text-start">
                                    <span className="wrap-anywhere">{group.name}</span>
                                    <Chip size="sm" variant="soft">
                                      {group.providers.length}{" "}
                                      {group.providers.length === 1 ? "model" : "models"}
                                    </Chip>
                                    <Accordion.Indicator />
                                  </Accordion.Trigger>
                                </Accordion.Heading>
                                <Accordion.Panel>
                                  <Accordion.Body>
                                    <ul className="space-y-1 text-foreground wrap-anywhere">
                                      {group.providers.map((key) => (
                                        <li key={key}>
                                          {data.models.find((m) => m.provider === key)?.label || key}
                                        </li>
                                      ))}
                                    </ul>
                                  </Accordion.Body>
                                </Accordion.Panel>
                              </Accordion.Item>
                            </Accordion>
                            {group.managed ? (
                              <span className="mt-3" title="Managed externally">
                                <PlugWire aria-label="Managed externally" />
                              </span>
                            ) : (
                              <Tooltip>
                                <Button
                                  size="sm"
                                  isIconOnly
                                  variant="tertiary"
                                  className="mt-2"
                                  isDisabled={saving}
                                  aria-label={(group.account ? "Disconnect " : "Remove ") + group.name}
                                  onPress={() => {
                                    setNotice("");
                                    setSaveError("");
                                    setRemoving(group);
                                  }}
                                >
                                  {group.account ? <ArrowRightFromSquare /> : <TrashBin />}
                                </Button>
                                <Tooltip.Content>
                                  {group.account ? "Disconnect account" : "Remove provider"}
                                </Tooltip.Content>
                              </Tooltip>
                            )}
                          </Reveal>
                        ))}
                      </AnimatePresence>
                      {removing && (
                        <Modal.Backdrop
                          variant="blur"
                          isOpen
                          isDismissable={!saving}
                          isKeyboardDismissDisabled={saving}
                          onOpenChange={(isOpen) => {
                            if (!isOpen && !saving) {
                              setSaveError("");
                              setRemoving(undefined);
                            }
                          }}
                        >
                          <Modal.Container size="sm" placement="center">
                            <Modal.Dialog className="wrap-anywhere">
                              <Modal.Header>
                                <Modal.Heading>
                                  {removing.account ? "Disconnect account?" : "Remove provider?"}
                                </Modal.Heading>
                              </Modal.Header>
                              <Modal.Body className="space-y-2">
                                <p>
                                  <strong>{removing.name}</strong>
                                </p>
                                <p>
                                  {removing.account
                                    ? "This unlinks the account and its models from Conduit on this device. It does not delete your account with the provider."
                                    : "This removes all models from this provider in your Conduit profile."}{" "}
                                  Existing chats and saved credentials are kept.
                                </p>
                                {!!affected.length && <p>Affected roles — {affected.join(", ")}</p>}
                                <p>
                                  Conduit will clear related assignments and remove these models from Council,
                                  fallback chains and pools.
                                </p>
                                {saveError && <p role="alert">{saveError}</p>}
                              </Modal.Body>
                              <Modal.Footer>
                                <Button
                                  autoFocus
                                  slot="close"
                                  size="sm"
                                  variant="outline"
                                  isDisabled={saving}
                                >
                                  Cancel
                                </Button>
                                <Button
                                  size="sm"
                                  variant="danger"
                                  isDisabled={saving}
                                  onPress={() => removeProvider(removing)}
                                >
                                  {saving
                                    ? "Updating…"
                                    : removing.account
                                      ? "Disconnect account"
                                      : "Remove provider"}
                                </Button>
                              </Modal.Footer>
                            </Modal.Dialog>
                          </Modal.Container>
                        </Modal.Backdrop>
                      )}
                      <Button
                        size="sm"
                        variant="secondary"
                        className="mt-3 w-full justify-start"
                        onPress={() => navigate("roles")}
                      >
                        <Sliders /> Assign models to roles <ChevronRight className="ms-auto" />
                      </Button>
                    </>
                  ) : editing ? (
                    <div className="flex min-h-52 flex-1 flex-col">
                      <ModelList
                        models={data.models}
                        selected={selected}
                        multiple={editing.multiple}
                        onChange={setSelected}
                      />
                      <div className="flex flex-wrap items-center justify-between gap-2 pt-3">
                        <Button
                          size="sm"
                          variant="ghost"
                          isDisabled={saving || !selected.length}
                          onPress={() => setSelected([])}
                        >
                          Clear selection
                        </Button>
                        <Button size="sm" isDisabled={saving} onPress={() => save(selected)}>
                          <Check />
                          {saving ? "Saving…" : "Save changes"}
                        </Button>
                      </div>
                    </div>
                  ) : (
                    <>
                      {data.roles.map((role) => (
                        <Button
                          variant="tertiary"
                          size="sm"
                          key={role.id}
                          id={"role-" + role.id}
                          className="mb-2 grid h-auto w-full grid-cols-[1fr_minmax(6rem,34%)_auto] gap-3 py-3 text-left whitespace-normal wrap-anywhere"
                          onPress={() => {
                            last.current = "role-" + role.id;
                            setNotice("");
                            setQuery("");
                            setEditing(role);
                            setSelected(role.providers);
                          }}
                        >
                          <span>
                            {role.label}
                            <small className={detail}>{role.description}</small>
                          </span>
                          <span
                            className="truncate text-end font-normal"
                            title={role.providers.map(modelName).join(", ")}
                          >
                            {role.providers.length ? role.providers.map(modelName).join(", ") : "Automatic"}
                          </span>
                          <ChevronRight />
                        </Button>
                      ))}
                    </>
                  )}
                </div>
              </section>
            </div>
          )}
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
