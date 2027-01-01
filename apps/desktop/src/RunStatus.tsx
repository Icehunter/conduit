import { permissionLabel } from "./permissionModes";
import { request } from "./api";
import { useEffect, useState } from "react";
import { Loader } from "@heroui-pro/react";
import { Button, Popover } from "@heroui/react";

export interface Progress {
  runId: string;
  started: number;
  updated: number;
  phase: string;
  tool?: string;
  status?: number;
  attempt?: number;
  retryAt?: number;
  warning?: string;
  quota?: string;
  reason?: string;
  notices?: number;
  compactions: number;
  model: string;
  mode: string;
  window: number;
  input: number;
  output: number;
  cost: number;
}

interface WindowUsage {
  Utilization: number;
  ResetsAt: string;
}
function PlanUsage({ cwd, provider }: { cwd: string; provider: string }) {
  const [state, setState] = useState<{ FiveHour: WindowUsage; SevenDay: WindowUsage }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function load() {
    setError("");
    setBusy(true);
    try {
      setState(await request("/api/usage/plan", { cwd, provider }, 15000));
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <Button size="sm" variant="secondary" onPress={load} isPending={busy}>
        Check Claude plan usage
      </Button>
      {error && <p role="alert">{error}</p>}
      {state &&
        [state.FiveHour, state.SevenDay].map((w, i) => (
          <p key={i}>
            {i ? "Weekly" : "Five hours"} ·{" "}
            {w.ResetsAt.startsWith("0001")
              ? "Unavailable"
              : Math.round(w.Utilization) + "% used · resets " + new Date(w.ResetsAt).toLocaleString()}
          </p>
        ))}
    </>
  );
}

export default function RunStatus({
  cwd,
  provider,
  run,
  active,
  stopping,
}: {
  cwd: string;
  provider?: string;
  run: Progress;
  active: boolean;
  stopping: boolean;
}) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!active) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [active]);
  const elapsed = Math.max(0, Math.floor(((active ? now : run.updated) - run.started) / 1000));
  const retry = Math.max(0, Math.ceil(((run.retryAt ?? 0) - now) / 1000));
  const label = stopping
    ? "Stopping…"
    : !active
      ? "Last turn"
      : run.retryAt
        ? [
            run.status ? "HTTP " + run.status : run.reason?.replace(/_/g, " "),
            retry ? "Retry in " + retry + "s" : "Retrying",
            run.attempt && "Attempt " + run.attempt,
          ]
            .filter(Boolean)
            .join(" · ")
        : [run.phase, run.tool].filter(Boolean).join(" ");
  const percent = run.input && run.window ? Math.round((run.input * 100) / run.window) + "% context" : "";
  return (
    <Popover>
      <Button
        variant="ghost"
        size="sm"
        aria-label="Run details"
        className="w-full min-w-0 justify-start gap-2"
      >
        {active && <Loader size="sm" variant="dots" aria-label="In progress" />}
        <span className="truncate" role="status">
          {label}
        </span>
        {active && (
          <span className="tabular-nums">
            {Math.floor(elapsed / 60)}:{String(elapsed % 60).padStart(2, "0")}
          </span>
        )}
        <span className="ms-auto truncate">
          {[
            run.warning && "Limit warning",
            run.compactions && "Compacted",
            percent,
            permissionLabel(run.mode),
          ]
            .filter(Boolean)
            .join(" · ")}
        </span>
      </Button>
      <Popover.Content placement="top" className="max-w-xs">
        <Popover.Dialog aria-label="Run details" className="grid gap-2">
          <Popover.Heading>{run.model}</Popover.Heading>
          <p>
            {label} · {permissionLabel(run.mode || "default")}
          </p>
          <p>
            Latest input · {run.input ? run.input.toLocaleString() : "—"} / {run.window.toLocaleString()}{" "}
            tokens
          </p>
          <p>Turn output · {run.output ? run.output.toLocaleString() : "—"} tokens</p>
          {run.cost > 0 && <p>Estimated turn cost · ${run.cost.toFixed(4)}</p>}
          {!!run.notices && <p>Run notices · {run.notices} (contents private)</p>}
          {run.compactions > 0 && <p>Context compactions · {run.compactions}</p>}
          {run.quota && <p>Remaining · {run.quota}</p>}
          {provider && <PlanUsage key={provider} cwd={cwd} provider={provider} />}
          {run.warning && <p role="status">{run.warning}</p>}
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  );
}
