import { useEffect, useRef, useState } from "react";
import { ListView, Segment } from "@heroui-pro/react";
import { Button, Form, Input, Label, Spinner, TextField } from "@heroui/react";
import { Check, Copy, Cup, LogoGithub, LogoGitlab, Plus, TrashBin } from "@gravity-ui/icons";
import { invoke } from "@tauri-apps/api/core";
import { request } from "./api";
import { Reveal } from "./workspaceMotion";

const services = [
  {
    id: "github",
    name: "GitHub",
    Icon: LogoGithub,
    server: "https://github.com",
    permissions: "read access to pull requests",
  },
  { id: "gitlab", name: "GitLab", Icon: LogoGitlab, server: "https://gitlab.com", permissions: "read_api" },
  { id: "gitea", name: "Gitea", Icon: Cup, server: "", permissions: "read:repository and read:user" },
];
type Service = (typeof services)[number];
type Connection = {
  id: string;
  provider: string;
  server: string;
  login: string;
  clientId?: string;
  method: "oauth" | "token";
};
type Login = { id: string; authUrl: string; userCode?: string };
const endpoint = "/api/connections";

function cancelLogin(id: string) {
  // A replacement attempt may already have expired this id.
  void request(endpoint + "/oauth/cancel", { id }).catch(() => {});
}

function AddConnection({
  service,
  accounts,
  close,
  changed,
}: {
  service: Service;
  accounts: Connection[];
  close: () => void;
  changed: () => void;
}) {
  const [server, setServer] = useState(service.server);
  const [browser, setBrowser] = useState(true);
  const [busy, setBusy] = useState(false);
  const [login, setLogin] = useState<Login>();
  const [copied, setCopied] = useState(false);
  const [error, fail] = useState("");
  const pending = useRef<AbortController | null>(null);
  const provider = service.id;
  const target = server.trim().replace(/\/+$/, "");
  const knownId = accounts.find(
    (c) => c.provider === provider && c.server === target && c.clientId,
  )?.clientId;
  useEffect(
    () => () => {
      pending.current?.abort();
    },
    [],
  );
  async function open(url: string, signal: AbortSignal) {
    fail("");
    try {
      await invoke("open_connection_browser", { url, server: target, provider });
    } catch {
      if (!signal.aborted) fail("Could not launch the browser. Try again or use an access token.");
    }
  }
  async function submit(data: FormData) {
    if (busy) return;
    setBusy(true);
    fail("");
    const job = new AbortController();
    pending.current = job;
    const { signal } = job;
    try {
      if (!browser) {
        await request(
          endpoint,
          { action: "add", provider, server: target, token: String(data.get("token")).trim() },
          30000,
          signal,
        );
      } else {
        const attempt = await request<Login>(
          endpoint + "/oauth/start",
          { provider, server: target, clientId: String(data.get("clientId")).trim() },
          30000,
          signal,
        );
        const { id } = attempt;
        if (signal.aborted) {
          cancelLogin(id);
          return;
        }
        signal.addEventListener("abort", () => cancelLogin(id), { once: true });
        setLogin(attempt);
        void open(attempt.authUrl, signal);
        while (!signal.aborted) {
          const result = await request<{ ok: boolean; error?: string } | null>(
            endpoint + "/oauth/status?id=" + encodeURIComponent(id),
            undefined,
            30000,
            signal,
          );
          if (result) {
            if (!result.ok) throw new Error(result.error || "Sign-in failed. Please retry.");
            break;
          }
          await new Promise((resolve) => setTimeout(resolve, 1000));
        }
      }
      if (signal.aborted) return;
      pending.current = null;
      changed();
    } catch (e) {
      if (signal.aborted) return;
      job.abort();
      setLogin(undefined);
      setBusy(false);
      fail(e instanceof Error ? e.message : String(e));
    }
  }
  return (
    <Reveal>
      <Form
        className="flex flex-col gap-4"
        onSubmit={(event) => {
          event.preventDefault();
          void submit(new FormData(event.currentTarget));
        }}
      >
        <h3 className="flex items-center gap-2 font-semibold">
          <service.Icon />
          Add {service.name}
        </h3>
        {login ? (
          <>
            <p className="wrap-anywhere">{target}</p>
            {login.userCode && (
              <div className="flex flex-wrap items-center gap-3">
                <span>Enter this code on GitHub</span>
                <code className="select-all text-xl tracking-widest">{login.userCode}</code>
                <Button
                  size="sm"
                  variant="secondary"
                  onPress={async () => {
                    try {
                      await navigator.clipboard.writeText(login.userCode!);
                      setCopied(true);
                    } catch {
                      fail("Select the code and copy it manually.");
                    }
                  }}
                >
                  {copied ? <Check /> : <Copy />}
                  {copied ? "Copied" : "Copy code"}
                </Button>
              </div>
            )}
            <div className="flex flex-wrap items-center gap-3">
              <span role="status" className="flex items-center gap-2">
                <Spinner size="sm" />
                Waiting for sign-in
              </span>
              <Button
                variant="secondary"
                size="sm"
                onPress={() => pending.current && open(login.authUrl, pending.current.signal)}
              >
                Reopen browser
              </Button>
            </div>
          </>
        ) : (
          <>
            <TextField type="url" isRequired fullWidth value={server} onChange={setServer} isDisabled={busy}>
              <Label>Server URL</Label>
              <Input placeholder="https://git.example.org" autoComplete="off" />
            </TextField>
            <Segment
              aria-label="Sign-in method"
              selectedKey={browser ? "oauth" : "token"}
              isDisabled={busy}
              onSelectionChange={(key) => {
                setBrowser(key === "oauth");
                fail("");
              }}
            >
              <Segment.Item id="oauth">Browser sign-in</Segment.Item>
              <Segment.Item id="token">Access token</Segment.Item>
            </Segment>
            {browser ? (
              <>
                <TextField
                  key={"id-" + (knownId ?? "")}
                  name="clientId"
                  defaultValue={knownId ?? ""}
                  fullWidth
                  isRequired
                  isDisabled={busy}
                >
                  <Label>Client ID</Label>
                  <Input autoComplete="off" />
                </TextField>
                <p className="text-sm wrap-anywhere">
                  {provider === "github" ? (
                    "Use the public client ID of a GitHub App with device flow enabled and read access to pull requests."
                  ) : (
                    <>
                      Register a public OAuth app on {service.name} with PKCE and {service.permissions}. Use
                      this redirect URI <code className="select-all">http://127.0.0.1:17879/callback</code>.
                    </>
                  )}{" "}
                  If you don't have a client ID, choose Access token.
                </p>
              </>
            ) : (
              <>
                <TextField
                  key={"token-" + server}
                  name="token"
                  type="password"
                  fullWidth
                  isRequired
                  isDisabled={busy}
                >
                  <Label>Personal access token</Label>
                  <Input autoComplete="off" />
                </TextField>
                <p className="text-sm">
                  Only use a token issued by this server. Grant {service.permissions}.
                </p>
              </>
            )}
          </>
        )}
        {error && (
          <p role="alert" className="text-danger">
            {error}
          </p>
        )}
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="ghost" onPress={close}>
            Cancel
          </Button>
          {!login && (
            <Button type="submit" isPending={busy}>
              {browser ? "Continue in browser" : "Connect"}
            </Button>
          )}
        </div>
      </Form>
    </Reveal>
  );
}

export default function Connections() {
  const [service, select] = useState<Service>();
  const [accounts, setAccounts] = useState<Connection[]>();
  const [remove, setRemove] = useState<Connection>();
  const [busy, setBusy] = useState(false);
  const [revision, reload] = useState(0);
  const [error, fail] = useState("");
  const [notice, setNotice] = useState("");
  useEffect(() => {
    const ctl = new AbortController();
    fail("");
    request<Connection[]>(endpoint, undefined, 30000, ctl.signal)
      .then((rows) => {
        if (!ctl.signal.aborted) setAccounts(rows ?? []);
      })
      .catch((e) => {
        if (!ctl.signal.aborted) fail(String(e));
      });
    return () => ctl.abort();
  }, [revision]);
  function changed() {
    setNotice(remove ? "Connection removed" : "Account connected");
    select(undefined);
    setRemove(undefined);
    setAccounts(undefined);
    reload((n) => n + 1);
    window.dispatchEvent(new Event("connections-changed"));
  }
  async function disconnect(account: Connection) {
    setBusy(true);
    fail("");
    try {
      await request(endpoint, { action: "remove", id: account.id });
      changed();
    } catch (e) {
      fail(String(e));
    } finally {
      setBusy(false);
    }
  }
  const detail = !!(remove || service);
  function back() {
    if (busy) return;
    select(undefined);
    setRemove(undefined);
    fail("");
  }
  useEffect(() => {
    if (!detail) return;
    function key(e: KeyboardEvent) {
      if (e.key === "Escape" && !e.defaultPrevented && !e.isComposing) {
        e.preventDefault();
        back();
      }
    }
    document.addEventListener("keydown", key, true);
    return () => document.removeEventListener("keydown", key, true);
  });
  return (
    <div className="flex flex-col gap-4">
      {notice && <p role="status">{notice}</p>}
      {error && (
        <div className="flex items-center justify-between gap-2">
          <p role="alert" className="text-danger">
            {error}
          </p>
          {!detail && (
            <Button variant="secondary" size="sm" onPress={() => reload((n) => n + 1)}>
              Retry
            </Button>
          )}
        </div>
      )}
      {!accounts ? (
        !error && <Spinner aria-label="Loading connections" />
      ) : service ? (
        <AddConnection service={service} accounts={accounts} close={back} changed={changed} />
      ) : remove ? (
        <Reveal>
          <div className="flex flex-col gap-4">
            <h3 className="font-semibold wrap-anywhere">
              Remove {remove.login} from {remove.server}?
            </h3>
            <p>
              Projects using this account will need another connection. This removes the local credential. You
              can revoke access separately on the server.
            </p>
            <div className="flex flex-wrap justify-end gap-2">
              <Button variant="ghost" onPress={back} isDisabled={busy}>
                Cancel
              </Button>
              <Button variant="danger" isPending={busy} onPress={() => disconnect(remove)}>
                Remove connection
              </Button>
            </div>
          </div>
        </Reveal>
      ) : (
        <>
          <div className="flex flex-wrap gap-2">
            {services.map((item) => (
              <Button
                key={item.id}
                variant="secondary"
                aria-label={"Add " + item.name}
                onPress={() => {
                  setNotice("");
                  select(item);
                }}
              >
                <item.Icon />
                {item.name}
                <Plus />
              </Button>
            ))}
          </div>
          {accounts.length ? (
            <ListView aria-label="Connected accounts" selectionMode="none">
              {accounts.map((account) => {
                const host = services.find((h) => h.id === account.provider);
                return (
                  <ListView.Item id={account.id} key={account.id} textValue={account.login}>
                    <ListView.ItemContent>
                      {host && <host.Icon />}
                      <div className="flex min-w-0 flex-col gap-1">
                        <ListView.Title className="whitespace-normal wrap-anywhere">
                          {account.login} · {host?.name}
                        </ListView.Title>
                        <ListView.Description className="whitespace-normal wrap-anywhere">
                          {account.server} · {account.method === "oauth" ? "Browser sign-in" : "Access token"}
                        </ListView.Description>
                      </div>
                    </ListView.ItemContent>
                    <ListView.ItemAction>
                      <Button
                        variant="ghost"
                        size="sm"
                        isIconOnly
                        aria-label={"Remove " + account.login + " from " + account.server}
                        onPress={() => {
                          setNotice("");
                          setRemove(account);
                        }}
                      >
                        <TrashBin />
                      </Button>
                    </ListView.ItemAction>
                  </ListView.Item>
                );
              })}
            </ListView>
          ) : (
            <p className="text-sm">
              Choose a service to add your first account. You can also connect self-hosted servers.
            </p>
          )}
        </>
      )}
    </div>
  );
}
