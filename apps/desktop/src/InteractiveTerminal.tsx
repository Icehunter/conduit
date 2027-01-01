import { useEffect, useRef, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { Loader } from "@heroui-pro/react";
import { Button, Chip } from "@heroui/react";
import { Play, Stop, Terminal as TerminalIcon } from "@gravity-ui/icons";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";

type Props = { cwd: string; active: boolean };

export default function InteractiveTerminal({ cwd, active }: Props) {
  return <Shell key={cwd} cwd={cwd} active={active} />;
}

function Shell({ cwd, active }: Props) {
  const host = useRef<HTMLDivElement>(null);
  const shell = useRef<Terminal | null>(null);
  const [run, setRun] = useState(0);
  const [phase, setPhase] = useState<"Ready" | "Starting" | "Running" | "Ended">("Ready");
  const [error, setError] = useState("");

  useEffect(() => {
    const el = host.current;
    if (!run || !el) return;
    let disposed = false;
    let id: string | undefined;
    let outstanding = 0;
    let writes = Promise.resolve();
    const term = new Terminal({
      scrollback: 3000,
      fontSize: 13,
      screenReaderMode: true,
      minimumContrastRatio: 4.5,
    });
    shell.current = term;
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);
    function update() {
      if (!el?.clientWidth || !el.clientHeight || disposed) return;
      const style = getComputedStyle(el);
      term.options.theme = {
        background: style.backgroundColor,
        foreground: style.color,
        cursor: style.color,
      };
      fit.fit();
    }
    update();
    const observer = new ResizeObserver(update);
    observer.observe(el);
    const theme = new MutationObserver(update);
    theme.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme", "class"] });

    function finish(reason?: unknown) {
      if (disposed) return;
      disposed = true;
      if (id) void invoke("terminal_stop", { id }).catch((e) => console.error("Closing terminal", e));
      term.options.disableStdin = true;
      setPhase("Ended");
      setError(reason ? String(reason) : "");
    }
    term.onResize(({ cols, rows }) => {
      if (id && !disposed) void invoke("terminal_resize", { id, cols, rows }).catch(finish);
    });
    term.onData((data) => {
      if (!id || disposed) return;
      if (outstanding + data.length > 256 * 1024) {
        setError("Terminal input is full. Paste a smaller selection.");
        return;
      }
      outstanding += data.length;
      writes = writes
        .then(async () => {
          if (!disposed) await invoke("terminal_input", { id, data });
        })
        .catch(finish)
        .finally(() => {
          outstanding -= data.length;
        });
    });
    async function connect() {
      id = await invoke<string>("terminal_start", { cwd, cols: term.cols, rows: term.rows });
      if (disposed) {
        await invoke("terminal_stop", { id });
        return;
      }
      setPhase("Running");
      if (el?.clientWidth) term.focus();
      const { cols, rows } = term;
      await invoke("terminal_resize", { id, cols, rows });
      // Read only after xterm has consumed the previous chunk, including split UTF-8.
      while (!disposed) {
        const chunk = await invoke<ArrayBuffer>("terminal_read", { id });
        if (disposed) return;
        if (!chunk.byteLength) return finish();
        await new Promise<void>((done) => term.write(new Uint8Array(chunk), done));
      }
    }
    void connect().catch(finish);
    return () => {
      if (!disposed && id)
        void invoke("terminal_stop", { id }).catch((e) => console.error("Closing terminal", e));
      disposed = true;
      observer.disconnect();
      theme.disconnect();
      term.dispose();
      shell.current = null;
    };
  }, [run, cwd]);

  useEffect(() => {
    if (active && phase === "Running") shell.current?.focus();
  }, [active, phase]);

  return (
    <section aria-label="Interactive terminal" className="flex h-full min-h-72 flex-col gap-3 py-2">
      <header className="flex flex-wrap items-center gap-2">
        <TerminalIcon aria-hidden />
        <span className="min-w-0 flex-1 truncate text-sm" title={cwd}>
          {cwd}
        </span>
        <Chip size="sm" variant="soft">
          {phase}
        </Chip>
        {phase === "Running" && (
          <Button
            size="sm"
            variant="secondary"
            onPress={() => {
              setRun(0);
              setPhase("Ready");
              setError("");
            }}
          >
            <Stop aria-hidden />
            Stop shell
          </Button>
        )}
      </header>
      {error && (
        <p role="alert" className="text-sm wrap-anywhere">
          {error}
        </p>
      )}
      {phase === "Starting" && <Loader label="Checking project trust" />}
      {(phase === "Ready" || phase === "Ended") && (
        <>
          <p className="text-sm">
            Start a local shell in this folder. Commands run with your permissions without further prompts.
            Closing this tab or Context stops the shell.
          </p>
          <Button
            size="sm"
            isDisabled={!cwd || !active}
            onPress={() => {
              setError("");
              setPhase("Starting");
              setRun((n) => n + 1);
            }}
          >
            <Play aria-hidden />
            Start shell
          </Button>
        </>
      )}
      <div
        data-terminal
        ref={host}
        className="min-h-0 flex-1 overflow-hidden bg-background text-foreground"
      />
    </section>
  );
}
