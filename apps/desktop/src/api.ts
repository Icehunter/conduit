import { invoke } from "@tauri-apps/api/core";

type Connection = { port: number; token: string };
export class RequestRejected extends Error {
  readonly code?: string;
  constructor(message: string, code?: string) {
    super(message);
    this.code = code;
  }
}

async function send(path: string, body?: unknown, signal?: AbortSignal) {
  // Rust rechecks the child on every call. Never replay a failed POST.
  const { port, token } = await invoke<Connection>("get_server_port");
  signal?.throwIfAborted();
  const response = await fetch(`http://127.0.0.1:${port}${path}`, {
    method: body === undefined ? "GET" : "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      ...(body === undefined ? {} : { "Content-Type": "application/json" }),
    },
    body: JSON.stringify(body),
    redirect: "error",
    signal,
  });
  if (!response.ok) {
    const detail = await response.json().catch(() => null);
    throw new RequestRejected(detail?.error?.message || `Conduit returned HTTP ${response.status}`, detail?.error?.type);
  }
  return response;
}

// Bound the IPC handshake as well as response reads. A late port lookup must
// never start a timed-out POST.
export async function request<T>(
  path: string,
  body?: unknown,
  timeout = 30000,
  cancel?: AbortSignal,
): Promise<T> {
  const ctl = new AbortController();
  const abort = () => ctl.abort(cancel?.reason);
  cancel?.throwIfAborted();
  cancel?.addEventListener("abort", abort, { once: true });
  const timer = setTimeout(
    () => ctl.abort(new Error("Conduit took too long to respond. Please retry.")),
    timeout,
  );
  try {
    return await Promise.race([
      send(path, body, ctl.signal).then(async (r) =>
        r.status === 204 ? (undefined as T) : ((await r.json()) as T),
      ),
      new Promise<never>((_, reject) =>
        ctl.signal.addEventListener("abort", () => reject(ctl.signal.reason), { once: true }),
      ),
    ]);
  } finally {
    clearTimeout(timer);
    cancel?.removeEventListener("abort", abort);
  }
}

// The sidecar flushes headers after registering the subscriber. Wait for that
// acknowledgement before sending a turn so even immediate replies are observed.
export async function subscribe<T>(
  id: string,
  onEvent: (event: T) => void,
  onError: (error: Error) => void,
  signal: AbortSignal,
): Promise<void> {
  const response = await send(`/api/sessions/${encodeURIComponent(id)}/events`, undefined, signal);
  if (!response.body) throw new Error("Conduit returned an empty event stream");
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  async function consume() {
    let pending = "";
    try {
      while (!signal.aborted) {
        const { value, done } = await reader.read();
        if (done) throw new Error("Lost the connection to Conduit. Reopen this chat to reload its history.");
        pending += decoder.decode(value, { stream: true });
        const lines = pending.split("\n");
        pending = lines.pop() ?? "";
        for (const line of lines) {
          if (!signal.aborted && line.startsWith("data:")) onEvent(JSON.parse(line.slice(5)));
        }
      }
    } finally {
      await reader.cancel().catch(() => {});
    }
  }
  void consume().catch((error) => {
    if (!signal.aborted) onError(error);
  });
}
