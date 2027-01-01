import { useEffect, useRef, useState } from "react";
import { ArrowLeft, ArrowRight, ArrowsRotateRight, Globe } from "@gravity-ui/icons";
import { Button, Form, Input, TextField, Tooltip } from "@heroui/react";
import { invoke } from "@tauri-apps/api/core";

type Bounds = { x: number; y: number; bottom: number; width: number; height: number };
type Action =
  | { kind: "open"; address: string; bounds: Bounds }
  | { kind: "show"; bounds: Bounds }
  | { kind: "back" | "forward" | "reload" | "location" | "hide" | "close" };

// Native child creation and destruction are asynchronous. Serialize across remounts too.
let pending = Promise.resolve();
function control(action: Action) {
  const result = pending.then(() => invoke<string | null>("browser_control", { action }));
  pending = result.then(
    () => undefined,
    () => undefined,
  );
  return result;
}

function addressFor(value: string) {
  const text = value.trim();
  const local = /^(localhost|127\.0\.0\.1|\[::1\])(:\d+)?([/?#]|$)/i.test(text);
  const url = new URL(local ? "http://" + text : /^[a-z][a-z\d+.-]*:/i.test(text) ? text : "https://" + text);
  if (!["http:", "https:"].includes(url.protocol) || url.username || url.password) throw new Error();
  return url.href;
}

function frame(node: HTMLElement): Bounds | null {
  // The native view sits above HTML. Hide it under dialogs and popovers, including
  // those opened outside Context. A compact Context drawer is itself a dialog.
  const overlay = Array.from(
    document.querySelectorAll(
      '[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"], [data-slot="popover-content"]',
    ),
  ).some((el) => !el.contains(node) && el.getClientRects().length > 0);
  if (overlay || node.closest('[data-sliding], [aria-hidden="true"], [inert]')) return null;
  const box = node.getBoundingClientRect();
  const x = Math.max(0, Math.ceil(box.left));
  const y = Math.max(0, Math.ceil(box.top));
  const width = Math.floor(Math.min(window.innerWidth, box.right)) - x;
  const height = Math.floor(Math.min(window.innerHeight, box.bottom)) - y;
  return width > 0 && height > 0 ? { x, y, bottom: window.innerHeight - y - height, width, height } : null;
}

export default function Browser({ active }: { active: boolean }) {
  const surface = useRef<HTMLDivElement>(null);
  const [address, setAddress] = useState("");
  const [current, setCurrent] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const editing = useRef(false);

  useEffect(
    () => () => {
      void control({ kind: "close" });
    },
    [],
  );

  const opened = Boolean(current);
  useEffect(() => {
    const node = surface.current;
    if (!opened || !node) return;
    if (!active) {
      void control({ kind: "hide" });
      return;
    }
    let mounted = true;
    let last = "";
    let raf = 0;
    function sync() {
      if (!node || !mounted) return;
      const bounds = frame(node);
      const key = JSON.stringify(bounds);
      if (last === key) return;
      last = key;
      void control(bounds ? { kind: "show", bounds } : { kind: "hide" }).catch((reason) => {
        if (mounted) setError(String(reason));
      });
    }
    function layout() {
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(sync);
    }
    const observer = new ResizeObserver(layout);
    observer.observe(node);
    const overlays = new MutationObserver(layout);
    overlays.observe(document.body, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ["aria-hidden", "inert", "hidden", "data-sliding"],
    });
    window.addEventListener("scroll", layout, true);
    window.addEventListener("resize", layout);
    sync();
    let checking = false;
    const timer = window.setInterval(async () => {
      sync();
      if (checking || last === "null") return;
      checking = true;
      try {
        const location = await control({ kind: "location" });
        if (mounted && location) {
          setCurrent(location);
          if (!editing.current) setAddress(location);
        }
      } catch (reason) {
        if (mounted) setError(String(reason));
      } finally {
        checking = false;
      }
    }, 800);
    return () => {
      mounted = false;
      clearInterval(timer);
      cancelAnimationFrame(raf);
      observer.disconnect();
      overlays.disconnect();
      window.removeEventListener("scroll", layout, true);
      window.removeEventListener("resize", layout);
    };
  }, [active, opened]);

  async function navigate(kind: "open" | "back" | "forward" | "reload") {
    if (busy || !active || !surface.current) return;
    setError("");
    setBusy(true);
    try {
      if (kind === "open") {
        const bounds = frame(surface.current);
        if (!bounds) throw new Error("Expand the browser pane to open this address.");
        let url;
        try {
          url = addressFor(address);
        } catch {
          setError("Enter a valid HTTP or HTTPS address without credentials.");
          return;
        }
        await control({ kind, address: url, bounds });
        setCurrent(url);
        setAddress(url);
      } else await control({ kind });
      editing.current = false;
    } catch (reason) {
      setError(String(reason));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="flex h-full min-h-0 flex-col gap-2" aria-label="Browser">
      <Form
        className="flex flex-col gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          void navigate("open");
        }}
      >
        <div className="flex items-center gap-1">
          {(
            [
              ["back", "Go back", ArrowLeft],
              ["forward", "Go forward", ArrowRight],
              ["reload", "Reload page", ArrowsRotateRight],
            ] as const
          ).map(([kind, label, Icon]) => (
            <Tooltip key={kind}>
              <Button
                type="button"
                size="sm"
                isIconOnly
                variant="tertiary"
                aria-label={label}
                isDisabled={busy || !opened}
                onPress={() => void navigate(kind)}
              >
                <Icon aria-hidden />
              </Button>
              <Tooltip.Content>{label}</Tooltip.Content>
            </Tooltip>
          ))}
          <span className="min-w-0 truncate text-xs" title={current}>
            {current ? new URL(current).host : "Private browsing"}
          </span>
        </div>
        <div className="flex min-w-0 items-center gap-1">
          <TextField
            aria-label="Web address"
            className="min-w-0 flex-1"
            value={address}
            onChange={(value) => {
              editing.current = true;
              setAddress(value);
            }}
          >
            <Input
              className="w-full"
              placeholder="Enter a URL"
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
              onFocus={(e) => {
                editing.current = true;
                e.target.select();
              }}
              onBlur={() => {
                editing.current = false;
              }}
            />
          </TextField>
          <Button size="sm" type="submit" isDisabled={busy || !address.trim()}>
            Go
          </Button>
        </div>
      </Form>
      {error && (
        <p role="alert" className="wrap-anywhere text-danger">
          {error}
        </p>
      )}
      <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2" ref={surface}>
        {!opened && (
          <>
            <Globe aria-hidden width={24} height={24} />
            <p className="text-center text-sm">Open a website or local development server.</p>
            <p className="text-center text-xs">Downloads and pop-ups are disabled.</p>
          </>
        )}
      </div>
    </section>
  );
}
