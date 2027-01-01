import { useEffect, useRef, useState } from "react";
import {
  Disclosure,
  Alert,
  Button,
  Card,
  FieldError,
  Form,
  Input,
  Label,
  Spinner,
  TextField,
} from "@heroui/react";
import { ListView, ModelSelector } from "@heroui-pro/react";
import { invoke } from "@tauri-apps/api/core";
import { request } from "./api";
import {
  ArrowLeft,
  ArrowRight,
  Check,
  Code,
  Copy,
  Key,
  LogoGithub,
  Server,
  Sparkles,
  Thunderbolt,
} from "@gravity-ui/icons";
import type { FetchModelsResult, OAuthStarted, ProbeResult, SaveResult } from "./types";

// First-run wizard per docs/ONBOARDING-SPEC.md. The launch gate in App.tsx
// decides whether this screen renders at all.

type Step = "choose" | "copilot" | "codex" | "grok" | "claude" | "apikey" | "openai" | "done";

const fields = "grid grid-cols-1 items-end gap-4 @lg:grid-cols-2 [&>*]:min-w-0";
const actions = "flex flex-wrap items-center justify-end gap-3";

const methods = [
  { id: "claude", icon: Sparkles, title: "Claude subscription", detail: "Sign in with your Claude account" },
  {
    id: "copilot",
    icon: LogoGithub,
    title: "GitHub Copilot",
    detail: "OAuth · Enter a device code on GitHub",
  },
  { id: "codex", icon: Code, title: "ChatGPT / Codex", detail: "OAuth · Sign in with your ChatGPT account" },
  { id: "grok", icon: Thunderbolt, title: "Grok / xAI", detail: "OAuth · Sign in with your xAI account" },
  { id: "apikey", icon: Key, title: "Anthropic API key", detail: "Use a key from the Anthropic Console" },
  {
    id: "openai",
    icon: Server,
    title: "OpenAI-compatible endpoint",
    detail: "Connect OpenAI, Ollama, LM Studio or another server",
  },
] as const;

function failResult(error: unknown): SaveResult {
  return { ok: false, error: String(error), email: null, displayName: null, subscriptionType: null };
}

const looksLikeUrl = (value: string) => /^https?:\/\//.test(value.trim());

export default function Onboarding({
  onFinished,
  onBack,
  parseError,
}: {
  onFinished: () => void;
  onBack?: () => void;
  parseError: string | null;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const selected = useRef<Step | null>(null);
  const attempt = useRef(0);
  const login = useRef<string | null>(null);
  const [step, setStep] = useState<Step>("choose");
  const [error, setError] = useState<SaveResult | null>(null);
  const [result, setResult] = useState<SaveResult | null>(null);
  const [saving, setSaving] = useState(false);

  // --- Path A: Browser sign-in ---
  const isOAuth = step === "claude" || step === "copilot" || step === "codex" || step === "grok";
  const [copied, setCopied] = useState(false);
  const pending = useRef<AbortController | null>(null);
  const [oauth, setOauth] = useState<OAuthStarted | null>(null);
  const [waiting, setWaiting] = useState(false);
  const [pastedCode, setPastedCode] = useState("");

  function cancelLogin() {
    const current = ++attempt.current;
    pending.current?.abort();
    pending.current = null;
    const id = login.current;
    login.current = null;
    if (id) {
      void request("/api/onboarding/oauth/cancel", { id }).catch((e) => {
        if (current === attempt.current) setError(failResult(e));
      });
    }
  }

  useEffect(() => () => cancelLogin(), []);

  useEffect(() => {
    if (!oauth) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    async function poll(id: string) {
      try {
        const res = await request<SaveResult | null>(`/api/onboarding/oauth/status?id=${id}`);
        if (!active || login.current !== id) return;
        if (!res) {
          timer = setTimeout(() => void poll(id), 850);
          return;
        }
        login.current = null;
        setWaiting(false);
        setOauth(null);
        if (res.ok) {
          setError(null);
          setResult(res);
          setStep("done");
        } else {
          setError(res);
        }
      } catch (e) {
        if (active && login.current === id) {
          cancelLogin();
          setWaiting(false);
          setOauth(null);
          setError(failResult(e));
        }
      }
    }
    void poll(oauth.id);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [oauth, step]);

  async function openBrowser(url: string) {
    const id = login.current;
    try {
      await invoke("open_browser", { url });
    } catch (e) {
      if (login.current === id) setError(failResult(e));
    }
  }

  async function startOauth() {
    setError(null);
    setPastedCode("");
    const current = ++attempt.current;
    setCopied(false);
    setWaiting(true);
    pending.current = new AbortController();
    try {
      const started = await request<OAuthStarted>(
        "/api/onboarding/oauth/start",
        { provider: step },
        30000,
        pending.current.signal,
      );
      if (attempt.current !== current) {
        await request("/api/onboarding/oauth/cancel", { id: started.id });
        return;
      }
      login.current = started.id;
      setOauth(started);
      await openBrowser(started.authUrl);
    } catch (e) {
      if (attempt.current !== current) return;
      setWaiting(false);
      setError(failResult(e));
    }
  }

  async function completeWithPastedCode() {
    const code = pastedCode.trim();
    if (!code || !oauth) return;
    setSaving(true);
    setError(null);
    try {
      await request("/api/onboarding/oauth/manual", { id: oauth.id, code });
      setPastedCode("");
    } catch (e) {
      setError(failResult(e));
    } finally {
      setSaving(false);
    }
  }

  // --- Path B: Anthropic API key ---
  const [bName, setBName] = useState("anthropic");
  const [bKey, setBKey] = useState("");

  async function saveApiKey(skipValidation: boolean) {
    setSaving(true);
    setError(null);
    try {
      const res = await request<SaveResult>("/api/onboarding/provider", {
        name: bName,
        apiKey: bKey,
        anthropic: true,
        skipValidation,
      });
      if (res.ok) {
        setResult(res);
        setStep("done");
      } else {
        setError(res);
      }
    } catch (e) {
      setError(failResult(e));
    }
    setSaving(false);
  }

  // --- Path C: OpenAI-compatible endpoint ---
  const [cName, setCName] = useState("");
  const [cBaseUrl, setCBaseUrl] = useState("");
  const [cApiKey, setCApiKey] = useState("");
  const [cContext, setCContext] = useState("");
  const [probes, setProbes] = useState<ProbeResult[]>([]);
  const [models, setModels] = useState<FetchModelsResult | null>(null);
  const [looking, setLooking] = useState(false);
  const [defaultModel, setDefaultModel] = useState("");
  const [pickerOpen, setPickerOpen] = useState(false);
  const [manualModel, setManualModel] = useState("");

  useEffect(() => {
    if (step !== "openai" || probes.length > 0) return;
    request<ProbeResult[]>("/api/onboarding/probes")
      .then(setProbes)
      .catch(() => setProbes([]));
  }, [step, probes.length]);

  function resetModels() {
    setModels(null);
    setManualModel("");
    setDefaultModel("");
  }

  async function findModels() {
    setLooking(true);
    setError(null);
    try {
      const res = await request<FetchModelsResult>("/api/onboarding/models", {
        baseUrl: cBaseUrl,
        apiKey: cApiKey.trim(),
      });
      setModels(res.models.length ? res : { models: [], error: "The server returned no models." });
      if (res.models.length > 0) setDefaultModel(res.models[0]);
    } catch (e) {
      setModels({ models: [], error: String(e) });
    }
    setLooking(false);
  }

  async function saveOpenAiProvider() {
    const discovered = models && !models.error ? models.models : [];
    const modelList = discovered.length > 0 ? discovered : manualModel.trim() ? [manualModel.trim()] : [];
    setSaving(true);
    setError(null);
    try {
      const res = await request<SaveResult>("/api/onboarding/provider", {
        name: cName,
        baseUrl: cBaseUrl,
        apiKey: cApiKey.trim() || null,
        contextWindow: cContext.trim() ? Number(cContext) : null,
        models: modelList,
        defaultModel: discovered.length ? defaultModel : manualModel.trim(),
      });
      if (res.ok) {
        setResult(res);
        setStep("done");
      } else {
        setError(res);
      }
    } catch (e) {
      setError(failResult(e));
    }
    setSaving(false);
  }

  function back() {
    if (saving) return;
    if (step === "done") return onFinished();
    if (step === "choose") return onBack?.();
    cancelLogin();
    setError(null);
    setOauth(null);
    setWaiting(false);
    setPastedCode("");
    setStep("choose");
  }

  useEffect(() => {
    const escape = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented || event.isComposing || pickerOpen) return;
      event.preventDefault();
      back();
    };
    document.addEventListener("keydown", escape, true);
    return () => document.removeEventListener("keydown", escape, true);
  });

  useEffect(() => {
    const target =
      step === "choose"
        ? selected.current
          ? `[data-method="${selected.current}"]`
          : "[data-back]"
        : step === "done"
          ? "[data-finish]"
          : "input, [data-signin]";
    // ListView mounts its rows after collecting items. Restore focus once the row exists.
    const frame = requestAnimationFrame(() => panel.current?.querySelector<HTMLElement>(target)?.focus());
    return () => cancelAnimationFrame(frame);
  }, [step]);

  const method = methods.find((item) => item.id === step);
  const title =
    step === "done"
      ? "Provider connected"
      : (method?.title ?? (onBack ? "Add a provider" : "Welcome to Conduit Code"));
  const contextValid = !cContext || (Number.isSafeInteger(+cContext) && +cContext > 0);
  const discovered = !!models?.models.length;
  const canSave =
    cName.trim() &&
    looksLikeUrl(cBaseUrl) &&
    contextValid &&
    !looking &&
    (discovered ? defaultModel : manualModel.trim());

  return (
    <div
      className={`@container m-auto w-full flex-none ${step === "choose" ? "max-w-lg" : "max-w-2xl"}`}
      ref={panel}
      data-step={step}
    >
      <Card
        variant={onBack ? "transparent" : "default"}
        className="gap-3 p-2 @sm:gap-5 @sm:p-6"
        aria-labelledby="setup-title"
      >
        {step !== "done" && (step !== "choose" || onBack) && (
          <Button
            data-back
            size="sm"
            variant="ghost"
            className="self-start"
            onPress={back}
            isDisabled={saving}
          >
            <ArrowLeft aria-hidden="true" /> {step === "choose" ? "Back to settings" : "Back"}
          </Button>
        )}
        <Card.Header className="flex-row items-center gap-4">
          {step === "choose" && <img src="/conduit-logo.png" alt="" width="36" height="36" />}
          {step === "done" && <Check className="text-success" width={30} height={30} aria-hidden="true" />}
          <div>
            <Card.Title
              id="setup-title"
              className="text-xl font-semibold"
              render={(props) => <h1 {...props} />}
            >
              {title}
            </Card.Title>
            <Card.Description className="text-foreground">
              {step === "choose" && "Choose how to connect your models."}
              {step === "openai" && "Connect a local server or a hosted API."}
              {step === "apikey" && "Conduit stores the key separately from your settings."}
              {isOAuth &&
                (step === "copilot"
                  ? "Enter the code shown here on GitHub and approve access for Copilot."
                  : "Sign in securely in your browser. Return here when you finish.")}
              {step === "done" &&
                (result?.email
                  ? `Signed in as ${result.displayName || result.email}${result.subscriptionType ? ` (${result.subscriptionType})` : ""}.`
                  : "Your default model is ready in the desktop app and the CLI.")}
            </Card.Description>
          </div>
        </Card.Header>

        {(parseError || error) && step !== "done" && (
          <Alert status="danger" role="alert">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Title>
                {parseError ? "Repair conduit.json before saving" : "Connection failed"}
              </Alert.Title>
              <Alert.Description>{parseError || error?.error}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}

        {step === "choose" && (
          <ListView aria-label="Provider types" variant="secondary" selectionMode="none">
            {methods.map(({ id, title, detail, icon: Icon }) => (
              <ListView.Item
                key={id}
                id={id}
                textValue={title}
                data-method={id}
                onHoverStart={({ target }) => {
                  // Keep Enter aligned with the pointer once focus is inside the list.
                  if (document.activeElement?.hasAttribute("data-method") && target instanceof HTMLElement)
                    target.focus({ preventScroll: true });
                }}
                onAction={() => {
                  selected.current = id;
                  setError(null);
                  setStep(id);
                }}
              >
                <ListView.ItemContent>
                  <Icon width={16} height={16} aria-hidden="true" />
                  <div className="flex min-w-0 flex-col">
                    <ListView.Title className="whitespace-normal">{title}</ListView.Title>
                    <ListView.Description className="text-foreground whitespace-normal">
                      {detail}
                    </ListView.Description>
                  </div>
                </ListView.ItemContent>
                <ListView.ItemAction>
                  <ArrowRight width={16} height={16} aria-hidden="true" />
                </ListView.ItemAction>
              </ListView.Item>
            ))}
          </ListView>
        )}

        {isOAuth && (
          <>
            {step === "claude" && (
              <Disclosure>
                <Disclosure.Heading>
                  <Disclosure.Trigger>
                    What access does Conduit request?
                    <Disclosure.Indicator />
                  </Disclosure.Trigger>
                </Disclosure.Heading>
                <Disclosure.Content>
                  <Disclosure.Body className="p-0">
                    <p>
                      Conduit can read your profile, use your subscription, access Claude Code sessions,
                      manage connectors, upload files and apply your privacy settings.
                    </p>
                  </Disclosure.Body>
                </Disclosure.Content>
              </Disclosure>
            )}
            {!oauth ? (
              <Button data-signin isPending={waiting} onPress={startOauth}>
                Open browser and sign in
              </Button>
            ) : (
              <>
                {oauth.userCode && (
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <code className="select-all text-2xl tracking-widest">{oauth.userCode}</code>
                    <Button
                      variant="secondary"
                      onPress={async () => {
                        try {
                          await navigator.clipboard.writeText(oauth.userCode!);
                          if (login.current === oauth.id) setCopied(true);
                        } catch {
                          if (login.current === oauth.id)
                            setError(failResult("Select the device code and copy it manually."));
                        }
                      }}
                    >
                      {copied ? <Check /> : <Copy />} {copied ? "Copied" : "Copy code"}
                    </Button>
                  </div>
                )}
                <div className={actions}>
                  <span role="status" className="flex items-center gap-2">
                    <Spinner size="sm" /> Waiting for sign-in
                  </span>
                  <Button variant="outline" onPress={() => openBrowser(oauth.authUrl)}>
                    Reopen browser
                  </Button>
                </div>
                {step === "claude" && oauth.manualUrl && (
                  <>
                    <div className={fields}>
                      <TextField value={pastedCode} onChange={setPastedCode} fullWidth>
                        <Label>Manual sign-in code</Label>
                        <Input autoComplete="off" placeholder="Paste the code" />
                      </TextField>
                      <Button variant="outline" onPress={() => openBrowser(oauth.manualUrl!)}>
                        Open manual sign-in
                      </Button>
                    </div>
                    <Button
                      isPending={saving}
                      isDisabled={!pastedCode.trim()}
                      onPress={completeWithPastedCode}
                    >
                      Complete sign-in
                    </Button>
                  </>
                )}
              </>
            )}
          </>
        )}

        {step === "apikey" && (
          <Form
            className="flex flex-col gap-5"
            onSubmit={(event) => {
              event.preventDefault();
              if (!saving) void saveApiKey(false);
            }}
          >
            <div className={fields}>
              <TextField fullWidth isRequired name="provider-name" value={bName} onChange={setBName}>
                <Label>Provider name</Label>
                <Input placeholder="anthropic" />
              </TextField>
              <TextField fullWidth isRequired name="api-key" value={bKey} onChange={setBKey}>
                <Label>API key</Label>
                <Input autoComplete="off" type="password" placeholder="sk-ant-…" />
              </TextField>
            </div>
            <div className={actions}>
              {error && (
                <Button
                  variant="outline"
                  isDisabled={saving || !bName.trim() || !bKey.trim()}
                  onPress={() => saveApiKey(true)}
                >
                  Save without validation
                </Button>
              )}
              <Button type="submit" isDisabled={!bName.trim() || !bKey.trim()} isPending={saving}>
                Validate and save
              </Button>
            </div>
          </Form>
        )}

        {step === "openai" && (
          <Form
            className="flex flex-col gap-5"
            onSubmit={(event) => {
              event.preventDefault();
              if (canSave && !saving) void saveOpenAiProvider();
            }}
          >
            {probes.some((p) => p.ok) && (
              <div className={actions}>
                {probes
                  .filter((p) => p.ok)
                  .map((p) => (
                    <Button
                      key={p.url}
                      size="sm"
                      variant="outline"
                      isDisabled={looking || saving}
                      onPress={() => {
                        resetModels();
                        setCApiKey("");
                        setCBaseUrl(p.url.replace(/\/models$/, ""));
                        if (!cName.trim()) setCName(p.kind);
                      }}
                    >
                      Use {p.kind} · {p.models} models
                    </Button>
                  ))}
              </div>
            )}
            <div className={fields}>
              <TextField fullWidth isRequired name="endpoint-name" value={cName} onChange={setCName}>
                <Label>Provider name</Label>
                <Input placeholder="local-server" />
              </TextField>
              <TextField
                fullWidth
                isRequired
                name="base-url"
                value={cBaseUrl}
                isDisabled={looking}
                isInvalid={!!cBaseUrl.trim() && !looksLikeUrl(cBaseUrl)}
                onChange={(value) => {
                  resetModels();
                  setCBaseUrl(value);
                }}
              >
                <Label>Base URL</Label>
                <Input placeholder="http://localhost:1234/v1" />
                <FieldError>Use http:// or https://</FieldError>
              </TextField>
              <TextField
                fullWidth
                name="endpoint-key"
                value={cApiKey}
                isDisabled={looking}
                onChange={(value) => {
                  resetModels();
                  setCApiKey(value);
                }}
              >
                <Label>API key (optional)</Label>
                <Input autoComplete="off" type="password" placeholder="Leave blank for local models" />
              </TextField>
              <TextField
                fullWidth
                name="context-window"
                value={cContext}
                onChange={setCContext}
                isInvalid={!contextValid}
              >
                <Label>Context window (optional)</Label>
                <Input type="number" min={1} placeholder="Tokens" />
                <FieldError>Enter a positive whole number.</FieldError>
              </TextField>
              {discovered ? (
                <ModelSelector
                  aria-label="Default model"
                  className="flex-col gap-2"
                  models={models.models.map((name) => ({ id: name, name }))}
                  value={defaultModel}
                  onChange={setDefaultModel}
                  onOpenChange={setPickerOpen}
                  isDisabled={looking || saving}
                >
                  <Label>Default model</Label>
                  <ModelSelector.Trigger className="w-full justify-between" variant="outline" />
                  <ModelSelector.Popover>
                    <ModelSelector.Search />
                    <ModelSelector.List />
                  </ModelSelector.Popover>
                </ModelSelector>
              ) : (
                <TextField fullWidth name="manual-model" value={manualModel} onChange={setManualModel}>
                  <Label>Model name</Label>
                  <Input placeholder="Enter a model ID or find models" />
                </TextField>
              )}
              <Button
                variant="outline"
                isDisabled={!looksLikeUrl(cBaseUrl) || saving}
                isPending={looking}
                onPress={findModels}
              >
                {looking ? "Finding models…" : "Find models"}
              </Button>
            </div>
            {models?.error && (
              <Alert status="warning" role="status">
                <Alert.Content>
                  <Alert.Title>Enter a model name manually</Alert.Title>
                  <Alert.Description>{models.error}</Alert.Description>
                </Alert.Content>
              </Alert>
            )}
            <div className={actions}>
              <Button type="submit" isDisabled={!canSave} isPending={saving}>
                Save provider
              </Button>
            </div>
          </Form>
        )}

        {step === "done" && (
          <Button data-finish onPress={onFinished}>
            Continue <ArrowRight aria-hidden="true" />
          </Button>
        )}
      </Card>
    </div>
  );
}
