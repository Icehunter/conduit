import { useEffect, useState } from "react";
import { Clock, ClockFill } from "@gravity-ui/icons";
import Nero, { type Scheduled } from "./Nero";
import { Button, Tooltip } from "@heroui/react";
import { request } from "./api";
import type { useChat } from "./useChat";

type Props = { chat: ReturnType<typeof useChat>; id?: string; neroOpen: boolean; onCloseNero: () => void };

export default function Schedule(props: Props) {
  return <SessionSchedule key={props.id} {...props} />;
}

function SessionSchedule({ chat, id, neroOpen, onCloseNero }: Props) {
  const [visible, setOpen] = useState(false);
  const open = visible || neroOpen;
  function close() {
    setOpen(false);
    setError("");
    if (neroOpen) onCloseNero();
  }
  const [pending, setPending] = useState(false);
  const [item, setItem] = useState<Scheduled | null>(null);
  const [readError, setReadError] = useState("");
  const [error, setError] = useState("");
  const path = "/api/sessions/" + encodeURIComponent(id ?? "") + "/schedule";

  // Go owns dispatch. Reconcile at the deadline, on opening and after Stop.
  useEffect(() => {
    if (pending || !id || chat.session?.readOnly || chat.session?.remote) return;
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      try {
        const next = await request<Scheduled | null>(path, undefined, 5000);
        if (!live) return;
        setReadError("");
        setItem(next);
        if (item && !next) {
          close();
          if (chat.phase === "ready" && chat.session && chat.session.id === id)
            void chat.resume(chat.session);
        }
        if (next && !next.failure) timer = setTimeout(read, Math.max(500, next.due - Date.now() + 100));
      } catch (e) {
        if (!live) return;
        setReadError(String(e));
        if (item || open) timer = setTimeout(read, 5000);
      }
    }
    void read();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [path, open, pending, chat.phase, item?.id]);

  async function change(content: string, delayMinutes: number) {
    if (!id || pending) return;
    setPending(true);
    setError("");
    try {
      if (item) {
        await request(path + "/" + item.id + "/cancel", {}, 5000);
        setItem(null);
      } else {
        const result = await request<Scheduled>(
          path,
          { content, delayMinutes, plan: chat.plan, effort: chat.effort },
          5000,
        );
        setItem(result);
      }
      close();
    } catch (e) {
      setError(String(e));
    } finally {
      setPending(false);
    }
  }
  const when = item
    ? new Date(item.due).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })
    : "";
  const title = item ? (item.failure ? "Follow-up failed" : "Follow-up · " + when) : "Schedule follow-up";
  return (
    <>
      {id && !chat.session?.readOnly && !chat.session?.remote && (
        <Tooltip>
          <Button
            size="sm"
            variant={item ? "secondary" : "ghost"}
            isIconOnly
            aria-label={title}
            onPress={() => {
              setError("");
              setOpen(true);
            }}
          >
            {item ? <ClockFill /> : <Clock />}
          </Button>
          <Tooltip.Content>{title}</Tooltip.Content>
        </Tooltip>
      )}
      <Nero
        chat={chat}
        open={open}
        onClose={close}
        item={item}
        error={error || readError}
        pending={pending}
        change={change}
      />
    </>
  );
}
