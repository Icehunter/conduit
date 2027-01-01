import { useLayoutEffect, useRef, useState } from "react";
import { Button, Modal } from "@heroui/react";
import { Loader } from "@heroui-pro/react";
import { request } from "./api";
import type { useChat } from "./useChat";

type Reply = { text: string; identity?: string; name?: string; tool?: string; mode?: "on" | "off" };

export function useLocalRouting(chat: ReturnType<typeof useChat>) {
  const { localTarget: target, setLocalTarget: setTarget } = chat;
  const [result, setResult] = useState<Reply>();
  const [pending, setPending] = useState(false);
  const abort = useRef<AbortController | null>(null);
  const command = useRef("");
  function close() {
    abort.current?.abort();
    setResult(undefined);
    setPending(false);
  }
  useLayoutEffect(() => {
    close();
    return () => abort.current?.abort();
  }, [chat.cwd, chat.session?.id]);
  async function send(input: string, confirmed?: Reply) {
    abort.current?.abort();
    const ctl = (abort.current = new AbortController());
    command.current = input;
    setPending(true);
    try {
      const reply = await request<Reply>(
        "/api/tools",
        {
          action: "local",
          cwd: chat.cwd,
          command: input,
          name: confirmed?.name ?? target,
          identity: confirmed?.identity,
          type: confirmed?.tool,
        },
        310000,
        ctl.signal,
      );
      if (ctl.signal.aborted) return;
      if (reply.mode) setTarget(reply.mode === "off" ? "" : (reply.name ?? ""));
      if (!reply.identity) chat.setDraft("");
      setResult(reply);
    } catch (e) {
      if (!ctl.signal.aborted) setResult({ text: String(e) });
    } finally {
      if (!ctl.signal.aborted) setPending(false);
    }
  }
  function handle(text: string) {
    const direct = /^\/local(?:-implement|-mode)?(?:\s|$)/.test(text);
    if (!direct && !target) return false;
    if (chat.files.length || chat.plan || !text || (!direct && text.startsWith("/"))) {
      chat.setError(
        "Local routing accepts text only. Leave Plan mode and remove attachments, or turn off local routing first.",
      );
      return true;
    }
    void send(direct ? text : "/local " + target + " " + text);
    return true;
  }
  const status = target && (
    <Button variant="secondary" size="sm" onPress={() => setTarget("")}>
      Local · {target} · Turn off
    </Button>
  );
  const dialog = (pending || result) && (
    <Modal.Backdrop
      variant="blur"
      isOpen
      onOpenChange={(open) => {
        if (!open) close();
      }}
    >
      <Modal.Container placement="center" size="lg">
        <Modal.Dialog>
          <Modal.Header>
            <Modal.Heading>Local routing</Modal.Heading>
          </Modal.Header>
          <Modal.Body>
            {pending ? (
              <Loader label="Contacting local router" />
            ) : (
              <>
                <pre className="whitespace-pre-wrap wrap-anywhere text-sm">{result?.text}</pre>
                {result?.identity && (
                  <pre className="whitespace-pre-wrap wrap-anywhere text-sm">{command.current}</pre>
                )}
                <p className="text-xs">Local prompts and responses stay out of the chat transcript.</p>
              </>
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="ghost" onPress={close}>
              {pending || result?.identity ? "Cancel" : "Close"}
            </Button>
            {!pending && result?.identity && (
              <Button onPress={() => void send(command.current, result)}>Send to {result.name}</Button>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
  return { handle, status, dialog };
}
