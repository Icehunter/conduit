import { useEffect, useRef, useState, type RefObject, type PointerEvent } from "react";
import { InlineSelect, Loader } from "@heroui-pro/react";
import { AddDevice, ShutdownDevice } from "./DeviceManager";
import {
  Surface,
  Button,
  FieldError,
  Form,
  Input,
  Header,
  Toolbar,
  Tooltip,
  ListBox,
  TextField,
} from "@heroui/react";
import {
  Camera,
  Video,
  StopFill,
  ArrowRotateLeft,
  ArrowRotateRight,
  ArrowsExpand,
  CircleFill,
  MagnifierMinus,
  MagnifierPlus,
  ArrowsRotateRight,
  House,
  PaperPlane,
  PlugConnection,
  Xmark,
} from "@gravity-ui/icons";
import { motion, useReducedMotion } from "motion/react";
import { invoke } from "@tauri-apps/api/core";

type Device = { id: string; name: string; runtime: string; booted: boolean };
type Session = { initialTurn: number; token: string; device: Device };

type Point = { x: number; y: number; aspect: number };
type SimulatorInput =
  | ({ kind: "tap" } & Point)
  | ({ kind: "swipe"; endX: number; endY: number } & Point)
  | { kind: "home" }
  | { kind: "text"; text: string };

function Controls({
  token,
  screen,
  frame,
  turn,
}: {
  frame: { width: number; height: number };
  turn: number;
  token: string;
  screen: RefObject<HTMLCanvasElement | null>;
}) {
  const viewport = useRef<HTMLDivElement>(null);
  const [bounds, setBounds] = useState({ width: 0, height: 0 });
  useEffect(() => {
    const observer = new ResizeObserver(([entry]) => setBounds(entry.contentRect));
    observer.observe(viewport.current!);
    return () => observer.disconnect();
  }, []);
  // idb streams raw portrait pixels. simctl can supply an already oriented frame.
  const angle = frame.width > frame.height ? 0 : -90 * turn;
  const landscape = angle % 180 !== 0;
  const w = landscape ? frame.height : frame.width;
  const h = landscape ? frame.width : frame.height;
  const rim = Math.max(4, Math.min(9, Math.min(bounds.width, bounds.height) * 0.015));
  const [zoom, setZoom] = useState<number | null>(null);
  const scale = frame.width
    ? zoom === null
      ? Math.max(0, Math.min((bounds.width - 2 * rim) / w, (bounds.height - 2 * rim) / h))
      : zoom / frame.width
    : 0;
  const radius = Math.min(frame.width, frame.height) * scale * 0.115;
  const [touch, setTouch] = useState<{ x: number; y: number }>();
  const reduced = useReducedMotion();
  function magnify(multiplier: number) {
    const img = screen.current;
    if (!img || !frame.width) return;
    setZoom(Math.max(frame.width * 0.05, Math.min(frame.width * 3, multiplier * img.clientWidth)));
  }
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [available, setAvailable] = useState<boolean>();
  const gesture = useRef<{ id: number; rect: DOMRect; start: Point } | null>(null);
  useEffect(() => {
    void invoke<boolean>("simulator_input_available", { token })
      .then(setAvailable)
      .catch(() => setAvailable(false));
  }, [token]);

  async function send(input: SimulatorInput) {
    if (busy || !available) return;
    setError("");
    setBusy(true);
    try {
      await invoke("simulator_input", { token, input });
      if (input.kind === "text") setText("");
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }

  function begin(e: PointerEvent<HTMLCanvasElement>) {
    if (!available || busy || !e.isPrimary || e.button !== 0) return;
    // Auto dimensions keep the image box flush with the visible screen.
    const rect = e.currentTarget.getBoundingClientRect();
    if (!rect.width || !rect.height) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    setTouch({ x: e.clientX, y: e.clientY });
    gesture.current = {
      id: e.pointerId,
      rect,
      start: {
        x: (e.clientX - rect.left) / rect.width,
        y: (e.clientY - rect.top) / rect.height,
        aspect: rect.width / rect.height,
      },
    };
  }

  function end(e: PointerEvent<HTMLCanvasElement>) {
    const drag = gesture.current;
    if (!drag || drag.id !== e.pointerId) return;
    setTouch(undefined);
    gesture.current = null;
    const { rect, start } = drag;
    const now = e.currentTarget.getBoundingClientRect();
    if (rect.width !== now.width || rect.height !== now.height) return;
    const endX = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const endY = Math.max(0, Math.min(1, (e.clientY - rect.top) / rect.height));
    const distance = Math.hypot((endX - start.x) * rect.width, (endY - start.y) * rect.height);
    void send(distance < 5 ? { kind: "tap", ...start } : { kind: "swipe", ...start, endX, endY });
  }

  return (
    <>
      <Toolbar aria-label="Simulator zoom" className="mx-auto flex gap-1">
        {(
          [
            ["Zoom out", MagnifierMinus, () => magnify(0.8)],
            ["Fit to panel", ArrowsExpand, () => setZoom(null)],
            ["Actual size", null, () => setZoom(frame.width || null)],
            ["Zoom in", MagnifierPlus, () => magnify(1.25)],
          ] as const
        ).map(([label, Icon, action]) => (
          <Tooltip key={label}>
            <Button size="sm" isIconOnly aria-label={label} variant="tertiary" onPress={action}>
              {Icon ? <Icon aria-hidden /> : "1:1"}
            </Button>
            <Tooltip.Content>{label}</Tooltip.Content>
          </Tooltip>
        ))}
      </Toolbar>
      <div ref={viewport} className="min-h-40 flex-1 overflow-auto flex">
        <Surface
          className="relative m-auto shrink-0 overflow-hidden bg-foreground"
          style={{
            width: w * scale + 2 * rim,
            height: h * scale + 2 * rim,
            borderRadius: radius + rim,
            visibility: scale ? "visible" : "hidden",
          }}
        >
          <canvas
            role="img"
            ref={screen}
            data-zoom={zoom ?? "fit"}
            className={`absolute left-1/2 top-1/2 max-w-none select-none motion-safe:transition-transform ${available ? "touch-none cursor-crosshair" : ""}`}
            style={{
              width: frame.width * scale,
              height: frame.height * scale,
              borderRadius: radius,
              transform: `translate(-50%,-50%) rotate(${angle}deg)`,
            }}
            aria-label="Live iOS simulator screen"
            draggable={false}
            onPointerDown={begin}
            onPointerMove={(e) => {
              if (gesture.current?.id === e.pointerId) setTouch({ x: e.clientX, y: e.clientY });
            }}
            onPointerUp={end}
            onLostPointerCapture={() => {
              setTouch(undefined);
              gesture.current = null;
            }}
          />
        </Surface>
        {touch && (
          <motion.span
            aria-hidden
            className="fixed pointer-events-none text-accent"
            style={{ left: touch.x - 10, top: touch.y - 10 }}
            initial={reduced ? false : { scale: 0.5 }}
            animate={{ scale: 1 }}
          >
            <CircleFill width={20} height={20} />
          </motion.span>
        )}
      </div>
      {available && (
        <>
          <Form
            className="mx-auto grid w-full min-w-0 max-w-lg grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              if (text) void send({ kind: "text", text });
            }}
          >
            <Tooltip>
              <Button
                size="sm"
                type="button"
                variant="secondary"
                isIconOnly
                aria-label="Home"
                isDisabled={busy}
                onPress={() => void send({ kind: "home" })}
              >
                <House />
              </Button>
              <Tooltip.Content>Home</Tooltip.Content>
            </Tooltip>
            <TextField
              aria-label="Simulator text"
              className="min-w-0 w-full"
              value={text}
              onChange={setText}
              isReadOnly={busy}
              maxLength={128}
              pattern="[ -~]+"
            >
              <Input className="min-w-0 w-full" placeholder="Type in focused field" autoComplete="off" />
              <FieldError>Use up to 128 printable ASCII characters.</FieldError>
            </TextField>
            <Tooltip>
              <Button size="sm" isIconOnly aria-label="Send text" type="submit" isDisabled={busy || !text}>
                <PaperPlane />
              </Button>
              <Tooltip.Content>Send text</Tooltip.Content>
            </Tooltip>
          </Form>
          <p
            className={`mx-auto text-center text-xs wrap-anywhere ${error ? "text-danger" : "text-muted"}`}
            role={error ? "alert" : "status"}
          >
            {error || (busy ? "Sending input…" : "Tap or drag on the screen to interact.")}
          </p>
        </>
      )}
      {available === false && (
        <p className="text-sm text-muted">
          Preview only. Check idb-cli and idb-companion, then reattach to enable input.
        </p>
      )}
    </>
  );
}

function Preview({ token, active, turn }: { token: string; active: boolean; turn: number }) {
  const [visible, setVisible] = useState(!document.hidden);
  const screen = useRef<HTMLCanvasElement>(null);
  const [frame, setFrame] = useState({ width: 0, height: 0 });
  const [error, setError] = useState("");
  const [revision, retry] = useState(0);
  useEffect(() => {
    const onChange = () => setVisible(!document.hidden);
    document.addEventListener("visibilitychange", onChange);
    return () => document.removeEventListener("visibilitychange", onChange);
  }, []);

  useEffect(() => {
    if (!active || !visible) return;
    let disposed = false;
    let timer: number;
    let failures = 0;
    setError("");
    setFrame({ width: 0, height: 0 });
    let first = true;
    async function capture() {
      const started = performance.now();
      try {
        const bytes = await invoke<ArrayBuffer>("simulator_frame", { token });
        if (disposed) return;
        const canvas = screen.current;
        if (canvas && bytes.byteLength) {
          // Decode offscreen. WebKit can blank an <img> between src changes,
          // especially when a slow JPEG is followed by a corrupt frame.
          const bitmap = await createImageBitmap(new Blob([bytes], { type: "image/jpeg" }));
          try {
            if (disposed || canvas !== screen.current) return;
            const { width, height } = bitmap;
            const context = canvas.getContext("2d");
            if (!context) throw new Error("Simulator display unavailable.");
            if (first || canvas.width !== width || canvas.height !== height) {
              first = false;
              canvas.width = width;
              canvas.height = height;
              setFrame({ width, height });
            }
            context.drawImage(bitmap, 0, 0);
          } finally {
            bitmap.close();
          }
        }
        failures = 0;
      } catch (e) {
        if (disposed) return;
        if (++failures >= 5) {
          setError(String(e));
          return;
        }
      }
      timer = window.setTimeout(
        capture,
        failures ? 500 : Math.max(0, 1000 / 30 - (performance.now() - started)),
      );
    }
    void capture();
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  }, [active, visible, token, revision]);

  if (!visible || !active) return null;
  if (error)
    return (
      <div className="grid gap-2">
        <p role="alert">{error}</p>
        <Button
          size="sm"
          variant="secondary"
          onPress={() => {
            setError("");
            retry((r) => r + 1);
          }}
        >
          <ArrowsRotateRight /> Retry preview
        </Button>
      </div>
    );
  return (
    <>
      {!frame.width && <Loader label="Waiting for the simulator display" />}
      <Controls turn={turn} token={token} screen={screen} frame={frame} />
    </>
  );
}

function DevicePicker({
  items,
  selected,
  disabled,
  select,
}: {
  items: Device[];
  selected: string;
  disabled?: boolean;
  select: (id: string) => void;
}) {
  return (
    <InlineSelect
      className="min-w-0 flex-1 max-w-xs"
      aria-label="Simulator device"
      isDisabled={disabled}
      value={selected}
      onChange={(key) => {
        if (key) select(String(key));
      }}
    >
      <InlineSelect.Trigger className="w-full justify-between">
        <InlineSelect.Value className="min-w-0 flex-1 truncate" />
        <InlineSelect.Indicator />
      </InlineSelect.Trigger>
      <InlineSelect.Popover placement="bottom start">
        <ListBox>
          {[true, false].map((booted) => {
            const devices = items.filter((device) => device.booted === booted);
            return devices.length ? (
              <ListBox.Section key={String(booted)}>
                <Header>{booted ? "Booted" : "Available (will boot)"}</Header>
                {devices.map((device) => (
                  <ListBox.Item
                    key={device.id}
                    id={device.id}
                    textValue={device.name + " · " + device.runtime}
                  >
                    <span className="flex-1 pe-2">{device.name}</span>
                    <span className="text-muted text-xs">{device.runtime}</span>
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </ListBox.Section>
            ) : null;
          })}
        </ListBox>
      </InlineSelect.Popover>
    </InlineSelect>
  );
}

function Attached({
  session,
  active,
  items,
  detach,
}: {
  session: Session;
  active: boolean;
  items: Device[];
  detach: (id?: string) => void;
}) {
  const { token, device } = session;
  const [turn, setTurn] = useState(session.initialTurn);
  const [recording, setRecording] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  async function run(action: "rotate" | "screenshot" | "record_start" | "record_stop", next = turn) {
    if (busy) return;
    setBusy(true);
    setError("");
    setMessage("");
    try {
      const path = await invoke<string>(
        "simulator_" + action,
        action === "rotate" ? { token, turn: (next + 4) % 4 } : { token },
      );
      if (action === "rotate") setTurn(next);
      else if (action === "record_start") setRecording(true);
      else setMessage("Saved " + path);
    } catch (e) {
      setError(String(e));
    } finally {
      if (action === "record_stop") setRecording(false);
      setBusy(false);
    }
  }
  useEffect(() => {
    if (!active && recording && !busy) void run("record_stop");
  }, [active, recording, busy]);
  return (
    <>
      <header className="flex items-center gap-1">
        <DevicePicker
          disabled={busy || recording}
          items={items}
          selected={device.id}
          select={(id) => {
            if (id !== device.id) detach(id);
          }}
        />
        <ShutdownDevice
          token={token}
          name={device.name}
          isDisabled={busy || recording}
          onShutdown={() => detach()}
        />
        <Button size="sm" variant="secondary" isDisabled={busy || recording} onPress={() => detach()}>
          <Xmark />
          Detach
        </Button>
      </header>
      <Preview token={token} active={active} turn={turn} />
      <Toolbar aria-label="Simulator controls" className="mx-auto flex gap-1">
        {(
          [
            ["Rotate left", ArrowRotateLeft, () => run("rotate", turn + 1)],
            ["Rotate right", ArrowRotateRight, () => run("rotate", turn - 1)],
            ["Take screenshot", Camera, () => run("screenshot")],
          ] as const
        ).map(([label, Icon, action]) => (
          <Tooltip key={label}>
            <Button
              isIconOnly
              aria-label={label}
              size="sm"
              variant="tertiary"
              isDisabled={busy}
              onPress={() => void action()}
            >
              <Icon />
            </Button>
            <Tooltip.Content>{label}</Tooltip.Content>
          </Tooltip>
        ))}
        <Button
          size="sm"
          aria-label={recording ? "Stop recording" : "Start recording"}
          variant={recording ? "danger" : "secondary"}
          isDisabled={busy}
          onPress={() => void run(recording ? "record_stop" : "record_start")}
        >
          {recording ? (
            <>
              <StopFill />
              Stop recording
            </>
          ) : (
            <>
              <Video />
              Record
            </>
          )}
        </Button>
      </Toolbar>
      {error && (
        <p className="text-danger wrap-anywhere" role="alert">
          {error}
        </p>
      )}
      {message && (
        <p className="text-xs text-muted wrap-anywhere" role="status">
          {message}
        </p>
      )}
    </>
  );
}

export default function Simulator({ active }: { active: boolean }) {
  const [items, setItems] = useState<Device[]>([]);
  const [selected, select] = useState("");
  const [session, setSession] = useState<Session>();
  const [pending, setPending] = useState<Device>();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [revision, refresh] = useState(0);

  useEffect(() => {
    if (!active || session || pending) return;
    let disposed = false;
    setLoading(true);
    setError("");
    setItems([]);
    invoke<Device[]>("simulator_list")
      .then((devices) => {
        if (disposed) return;
        setItems(devices);
        select((id) => (devices.some((device) => device.id === id) ? id : (devices[0]?.id ?? "")));
      })
      .catch((e) => {
        if (!disposed) setError(String(e));
      })
      .finally(() => {
        if (!disposed) setLoading(false);
      });
    return () => {
      disposed = true;
    };
  }, [active, revision, session, pending]);

  useEffect(() => {
    if (!pending) return;
    let disposed = false;
    let attached = "";
    function release() {
      if (attached) void invoke("simulator_detach", { token: attached }).catch(console.error);
    }
    invoke<[string, number]>("simulator_attach", { id: pending.id, boot: !pending.booted })
      .then(([token, initialTurn]) => {
        attached = token;
        if (disposed) release();
        else {
          setItems((list) => list.map((d) => (d.id === pending.id ? { ...d, booted: true } : d)));
          setSession({ token, initialTurn, device: pending });
        }
      })
      .catch((e) => {
        if (!disposed) setError(String(e));
      });
    return () => {
      disposed = true;
      release();
    };
  }, [pending]);

  const device = items.find((d) => d.id === selected);
  return (
    <section aria-label="iOS Simulator" className="flex min-h-0 min-w-0 flex-1 flex-col gap-3 px-1 py-2">
      {session ? (
        <Attached
          key={session.token}
          session={session}
          active={active}
          items={items}
          detach={(id) => {
            if (id) select(id);
            setPending(undefined);
            setSession(undefined);
          }}
        />
      ) : (
        <>
          <header className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="font-medium">Available devices</h3>
            {!pending && (
              <AddDevice
                onCreated={(id) => {
                  select(id);
                  refresh((r) => r + 1);
                }}
              />
            )}
            {pending ? (
              <Button
                size="sm"
                variant="secondary"
                onPress={() => {
                  setPending(undefined);
                  setSession(undefined);
                }}
              >
                <Xmark /> {error ? "Back" : "Cancel preview"}
              </Button>
            ) : (
              <Button
                size="sm"
                variant="secondary"
                isDisabled={loading}
                onPress={() => refresh((r) => r + 1)}
              >
                <ArrowsRotateRight /> Refresh
              </Button>
            )}
          </header>
          {error ? (
            <p role="alert">{error}</p>
          ) : pending ? (
            <Loader label={pending.booted ? "Attaching simulator" : "Booting simulator"} />
          ) : loading ? (
            <Loader label="Finding available simulators" />
          ) : !items.length ? (
            <p>Install an iOS runtime and choose Add simulator.</p>
          ) : (
            <>
              <div className="flex">
                <DevicePicker items={items} selected={selected} select={select} />
              </div>
              <p className="text-sm">
                View and control the entire simulator locally. Frames stay out of chat. Detaching stops
                capture and leaves the simulator running.
              </p>
              <Button
                isDisabled={!device}
                onPress={() => {
                  if (device) setPending(device);
                }}
              >
                <PlugConnection /> {device?.booted ? "Attach simulator" : "Boot and attach"}
              </Button>
            </>
          )}
        </>
      )}{" "}
    </section>
  );
}
