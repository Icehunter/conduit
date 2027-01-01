import { Loader } from "@heroui-pro/react";
import { Markdown } from "@heroui-pro/react/markdown";
import { Button, Form, Input, Modal, TextField } from "@heroui/react";
import { useEffect, useState } from "react";
import { request } from "./api";

interface Props {
  cwd: string;
  id: string;
  question: string;
  close: () => void;
}

export default function SideQuestion({ cwd, id, question, close }: Props) {
  const [origin] = useState({ cwd, id });
  const [draft, setDraft] = useState("");
  const [prompt, setPrompt] = useState(question.trim());
  const [answer, setAnswer] = useState("");
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!prompt || origin.cwd !== cwd || origin.id !== id) return;
    const controller = new AbortController();
    setAnswer("");
    setError("");
    // Defer the POST until after Strict Mode's initial mount probe.
    const timer = setTimeout(() => {
      request<{ answer: string }>(
        "/api/sessions/" + encodeURIComponent(id) + "/btw",
        { cwd, question: prompt },
        125000,
        controller.signal,
      )
        .then((result) => {
          if (!controller.signal.aborted) setAnswer(result.answer);
        })
        .catch((e) => {
          if (!controller.signal.aborted) setError(e instanceof Error ? e.message : String(e));
        });
    }, 0);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [cwd, id, origin, prompt, attempt]);

  useEffect(() => {
    if (origin.cwd !== cwd || origin.id !== id) close();
  }, [cwd, id, origin, close]);

  return (
    <Modal.Backdrop variant="blur" isOpen onOpenChange={(open) => !open && close()}>
      <Modal.Container placement="center" size="lg" scroll="inside">
        <Modal.Dialog>
          <Modal.Header>
            <Modal.Heading>Side question</Modal.Heading>
            <p className="text-sm text-muted">Uses completed turns. No tools or chat history changes.</p>
          </Modal.Header>
          <Modal.Body className="gap-4 wrap-anywhere">
            {prompt && <p className="font-medium whitespace-pre-wrap">{prompt}</p>}
            {!prompt ? (
              <Form
                className="flex items-center gap-2"
                onSubmit={(e) => {
                  e.preventDefault();
                  setPrompt(draft.trim());
                }}
              >
                <TextField className="min-w-0 flex-1" aria-label="Question" value={draft} onChange={setDraft}>
                  <Input autoFocus placeholder="Ask about this chat…" />
                </TextField>
                <Button type="submit" isDisabled={!draft.trim()}>
                  Ask
                </Button>
              </Form>
            ) : error ? (
              <p role="alert">{error}</p>
            ) : answer ? (
              <div role="status">
                <Markdown
                  components={{
                    img: ({ alt }) => <span>{alt}</span>,
                    a: ({ children, href }) => (
                      <span>
                        {children}
                        {href && " (" + href + ")"}
                      </span>
                    ),
                  }}
                >
                  {answer}
                </Markdown>
              </div>
            ) : (
              <Loader size="sm" label="Thinking…" />
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button size="sm" variant="secondary" onPress={close}>
              {answer || error ? "Close" : "Cancel"}
            </Button>
            {error && (
              <Button size="sm" onPress={() => setAttempt((current) => current + 1)}>
                Retry
              </Button>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
