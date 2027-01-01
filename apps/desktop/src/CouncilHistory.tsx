import { useEffect, useState } from "react";
import { ListView, Loader } from "@heroui-pro/react";
import { Button, Modal, SearchField } from "@heroui/react";
import { ArrowLeft } from "@gravity-ui/icons";
import { request } from "./api";

type Debate = { name: string; question: string; summary?: string };

export default function CouncilHistory({ cwd, close }: { cwd: string; close: () => void }) {
  const [name, setName] = useState("");
  const [query, setQuery] = useState("");
  const [rows, setRows] = useState<Debate[]>();
  const [text, setText] = useState<string>();
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  const path = "/api/council/history?cwd=" + encodeURIComponent(cwd);
  useEffect(() => {
    const controller = new AbortController();
    setError("");
    if (!name) {
      setRows(undefined);
      request<Debate[]>(path, undefined, 10000, controller.signal)
        .then((result) => {
          if (!controller.signal.aborted) setRows(result);
        })
        .catch((e) => {
          if (!controller.signal.aborted) setError(String(e));
        });
    } else {
      setText(undefined);
      request<{ text: string }>(
        path + "&name=" + encodeURIComponent(name),
        undefined,
        10000,
        controller.signal,
      )
        .then((result) => {
          if (!controller.signal.aborted) setText(result.text);
        })
        .catch((e) => {
          if (!controller.signal.aborted) setError(String(e));
        });
    }
    return () => controller.abort();
  }, [name, path, retry]);
  const filtered = rows?.filter((row) =>
    [row.question, row.summary, row.name].some((value) =>
      value?.toLowerCase().includes(query.trim().toLowerCase()),
    ),
  );
  function back() {
    setName("");
    setText(undefined);
  }
  useEffect(() => {
    if (!name) return;
    // WebKit may leave focus on the document when the selected row unmounts.
    function onKey(event: KeyboardEvent) {
      if (event.key !== "Escape" || event.isComposing) return;
      event.preventDefault();
      event.stopPropagation();
      back();
    }
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [name]);
  return (
    <Modal.Backdrop
      variant="blur"
      isOpen
      onOpenChange={(open) => {
        if (!open) {
          if (name) back();
          else close();
        }
      }}
    >
      <Modal.Container size="lg" placement="center">
        <Modal.Dialog>
          <Modal.Header>
            <Modal.Heading>{name ? "Council transcript" : "Council history"}</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="gap-3">
            {name ? (
              <Button className="self-start" variant="ghost" size="sm" onPress={back}>
                <ArrowLeft />
                Back to history
              </Button>
            ) : (
              <SearchField aria-label="Search Council history" fullWidth value={query} onChange={setQuery}>
                <SearchField.Group>
                  <SearchField.SearchIcon />
                  <SearchField.Input placeholder="Find a question or decision" className="w-full min-w-0" />
                  <SearchField.ClearButton />
                </SearchField.Group>
              </SearchField>
            )}
            {error ? (
              <p role="alert">{error}</p>
            ) : name ? (
              text === undefined ? (
                <Loader label="Reading transcript" />
              ) : (
                <pre
                  tabIndex={0}
                  aria-label="Council transcript text"
                  className="max-h-[55dvh] overflow-auto whitespace-pre-wrap wrap-anywhere text-sm"
                >
                  {text}
                </pre>
              )
            ) : !filtered ? (
              <Loader label="Loading Council history" />
            ) : !filtered.length ? (
              <p role="status">
                {rows?.length
                  ? "No matching debates."
                  : "No saved debates in this project. Start one with /council followed by your question."}
              </p>
            ) : (
              <>
                <p className="text-sm text-muted">
                  Latest 100 debates in this project, newest first. Times in UTC.
                </p>
                <ListView
                  aria-label="Saved debates"
                  className="max-h-[48dvh] overflow-auto"
                  onAction={(key) => setName(String(key))}
                >
                  {filtered.map((row) => (
                    <ListView.Item key={row.name} id={row.name} textValue={row.question || row.name}>
                      <ListView.ItemContent>
                        <ListView.Title>{row.question || "Council debate"}</ListView.Title>
                        <ListView.Description className="text-foreground">
                          {row.name.slice(0, 10)} · {row.name.slice(11, 19).replace(/-/g, ":")}
                          {row.summary && " · " + row.summary}
                        </ListView.Description>
                      </ListView.ItemContent>
                    </ListView.Item>
                  ))}
                </ListView>
              </>
            )}
          </Modal.Body>
          <Modal.Footer>
            {error && (
              <Button variant="secondary" onPress={() => setRetry(retry + 1)}>
                Retry
              </Button>
            )}
            <Button variant="ghost" onPress={close}>
              Close
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
