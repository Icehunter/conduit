import { useEffect, useState } from "react";
import { ListView, Segment, useSidebar } from "@heroui-pro/react";
import { Button, Dropdown, SearchField, Spinner } from "@heroui/react";
import {
  ArrowLeft,
  CodePullRequest,
  FileText,
  Files,
  LayoutList,
  Paperclip,
  Sparkles,
  TrashBin,
  Xmark,
} from "@gravity-ui/icons";
import { request } from "./api";
import ProjectFiles from "./ProjectFiles";
import { views, type ContextTab } from "./WorkspaceTabs";
import type { useChat } from "./useChat";
import { asFile, imageURL, type Attachment } from "./attachments";
type Upload = Attachment & { id: string; sessionId: string; kept: boolean };
export type Pane = "space" | "review";

export function usePaneEscape(active: boolean, back: () => void) {
  useEffect(() => {
    if (!active) return;
    function escape(e: KeyboardEvent) {
      if (
        e.key !== "Escape" ||
        e.defaultPrevented ||
        e.isComposing ||
        (e.target instanceof Element && e.target.closest("#context-panel")) ||
        document.querySelector('[role="dialog"],[role="menu"],[role="listbox"]')
      )
        return;
      e.preventDefault();
      back();
    }
    window.addEventListener("keydown", escape);
    return () => window.removeEventListener("keydown", escape);
  }, [active, back]);
}

export function Destinations({
  active,
  open,
  show,
}: {
  active?: Pane;
  open: (id: Pane | "nero") => void;
  show: (tab: ContextTab) => void;
}) {
  const { setMobileOpen } = useSidebar();
  function go(action: () => void) {
    setMobileOpen(false);
    action();
  }
  return (
    <>
      <Button
        size="sm"
        variant="ghost"
        className="w-full justify-start"
        onPress={() => go(() => open("nero"))}
      >
        <Sparkles />
        Nero
      </Button>
      {(
        [
          ["space", "Space", Files],
          ["review", "Code Review", CodePullRequest],
        ] as const
      ).map(([id, label, Icon]) => (
        <Button
          key={id}
          size="sm"
          variant={active === id ? "secondary" : "ghost"}
          aria-current={active === id ? "page" : undefined}
          className="w-full justify-start"
          onPress={() => go(() => open(id))}
        >
          <Icon /> {label}
        </Button>
      ))}
      <Dropdown>
        <Button size="sm" variant="ghost" className="w-full justify-start">
          <LayoutList />
          More
        </Button>
        <Dropdown.Popover placement="right top">
          <Dropdown.Menu aria-label="More destinations">
            {(Object.keys(views) as ContextTab[]).map((id) => {
              const [name, Icon] = views[id];
              return (
                <Dropdown.Item key={id} id={id} textValue={name} onAction={() => go(() => show(id))}>
                  <Icon />
                  {name}
                </Dropdown.Item>
              );
            })}
            <Dropdown.Item id="scheduled" textValue="Scheduled" onAction={() => go(() => open("nero"))}>
              <Sparkles />
              Scheduled
            </Dropdown.Item>
          </Dropdown.Menu>
        </Dropdown.Popover>
      </Dropdown>
    </>
  );
}

export default function Space({ chat, close }: { chat: ReturnType<typeof useChat>; close: () => void }) {
  const [tab, change] = useState("all");
  const [search, setSearch] = useState("");
  const [items, setItems] = useState<Upload[]>();
  const [file, preview] = useState<Upload>();
  const [error, fail] = useState("");
  const [confirm, ask] = useState(false);
  const [busy, setBusy] = useState(false);
  const cwd = chat.cwd;
  useEffect(() => {
    const controller = new AbortController();
    request<Upload[]>(
      "/api/kept-uploads?" + new URLSearchParams({ cwd }),
      undefined,
      30000,
      controller.signal,
    )
      .then((rows) => setItems(rows ?? []))
      .catch((e) => {
        if (!controller.signal.aborted) fail(String(e));
      });
    return () => controller.abort();
  }, [cwd]);
  function back() {
    ask(false);
    fail("");
    preview(undefined);
  }
  async function remove() {
    if (!file?.kept || busy) return;
    setBusy(true);
    try {
      await request("/api/kept-uploads/remove", { cwd, id: file.id });
      setItems((rows) => rows?.filter((row) => row.id !== file.id));
      back();
    } catch (e) {
      fail(String(e));
    } finally {
      setBusy(false);
    }
  }
  function attach(f: File) {
    void chat.addFiles([f]);
    close();
  }
  const matches = (f: Attachment) => f.name.toLowerCase().includes(search.trim().toLowerCase());
  const rows = (items ?? []).filter((row) => (tab === "all" || row.kept) && matches(row));
  usePaneEscape(!busy, () => {
    if (confirm) ask(false);
    else if (file) back();
    else close();
  });
  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-6 p-4 @lg:px-10 @lg:py-8">
      <div className="flex items-center gap-3">
        {file && (
          <Button
            isDisabled={busy}
            size="sm"
            isIconOnly
            variant="ghost"
            aria-label="Back to files"
            onPress={back}
          >
            <ArrowLeft />
          </Button>
        )}
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-2xl font-semibold">{file?.name ?? "Space"}</h2>
          <p className="truncate text-xs text-muted" title={cwd}>
            {cwd}
          </p>
        </div>
        <Button
          size="sm"
          isIconOnly
          aria-label="Close Space"
          variant="ghost"
          isDisabled={busy}
          onPress={close}
        >
          <Xmark />
        </Button>
      </div>
      <div className="flex min-w-0 flex-col gap-4 pb-6">
        {error && (
          <p role="alert" className="wrap-anywhere text-danger">
            {error}
          </p>
        )}
        {file ? (
          <>
            <div className="flex flex-wrap gap-2">
              <Button
                size="sm"
                isDisabled={busy || chat.reading}
                onPress={() => attach(asFile(file))}
              >
                <Paperclip />
                Attach to draft
              </Button>
              <Button
                size="sm"
                variant="secondary"
                onPress={() => {
                  const a = document.createElement("a");
                  a.href = URL.createObjectURL(asFile(file));
                  a.download = file.name;
                  a.click();
                  setTimeout(() => URL.revokeObjectURL(a.href), 10000);
                }}
              >
                Download
              </Button>
              {file.kept && !confirm && (
                <Button size="sm" variant="danger-soft" onPress={() => ask(true)}>
                  <TrashBin />
                  Remove copy
                </Button>
              )}
            </div>
            {confirm && (
              <>
                <p>Remove this saved copy from Space permanently? The original file stays on disk.</p>
                <div className="flex gap-2">
                  <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => ask(false)}>
                    Cancel
                  </Button>
                  <Button size="sm" variant="danger" isPending={busy} onPress={() => void remove()}>
                    Remove copy
                  </Button>
                </div>
              </>
            )}
            {imageURL(file) ? <img className="max-h-[60vh] object-contain" src={imageURL(file)} alt={file.name} /> : file.data ? <p>PDF · {file.size.toLocaleString()} bytes. Download to view.</p> : <pre className="overflow-auto whitespace-pre-wrap wrap-anywhere text-sm">{file.text}</pre>}
          </>
        ) : (
          <>
            <Segment
              aria-label="Space files"
              size="sm"
              selectedKey={tab}
              onSelectionChange={(k) => change(String(k))}
              className="w-full shrink-0"
            >
              <Segment.Item className="flex-1" id="all">
                All uploads
              </Segment.Item>
              <Segment.Item className="flex-1" id="kept">
                Kept
              </Segment.Item>
              <Segment.Item className="flex-1" id="project">
                Project
              </Segment.Item>
            </Segment>
            {tab === "project" ? (
              <ProjectFiles cwd={cwd} attach={attach} />
            ) : (
              <>
                <SearchField aria-label="Search uploads" value={search} onChange={setSearch} fullWidth>
                  <SearchField.Group>
                    <SearchField.SearchIcon />
                    <SearchField.Input placeholder="Search uploads…" />
                    <SearchField.ClearButton />
                  </SearchField.Group>
                </SearchField>
                {tab === "all" && chat.files.some(matches) && (
                  <section className="grid gap-2">
                    <h3 className="text-sm font-medium">Current draft</h3>
                    {chat.files.map(
                      (f, i) =>
                        matches(f) && (
                          <div className="flex items-center gap-2" key={i}>
                            <Paperclip />
                            <span className="flex-1 truncate">{f.name}</span>
                            <Button
                              size="sm"
                              isIconOnly
                              variant="secondary"
                              aria-label={"Detach " + f.name}
                              onPress={() => chat.removeFile(i)}
                            >
                              <Xmark />
                            </Button>
                          </div>
                        ),
                    )}
                  </section>
                )}
                {!items && !error ? (
                  <Spinner aria-label="Loading uploads" />
                ) : rows.length ? (
                  <ListView
                    aria-label="Project uploads"
                    items={rows}
                    onAction={(key) => preview(rows.find((r) => r.id === key))}
                  >
                    {(row) => (
                      <ListView.Item id={row.id} textValue={row.name}>
                        <ListView.ItemContent>
                          <FileText />
                          <div className="min-w-0">
                            <ListView.Title className="truncate">{row.name}</ListView.Title>
                            <ListView.Description>
                              {row.kept ? "Kept copy" : "Chat upload"} · {row.size.toLocaleString()} bytes
                            </ListView.Description>
                          </div>
                        </ListView.ItemContent>
                      </ListView.Item>
                    )}
                  </ListView>
                ) : (
                  !error && (
                    <p className="text-sm text-muted">
                      {search
                        ? "No matching uploads."
                        : tab === "kept"
                          ? "Copies you keep when deleting chats appear here."
                          : "No sent uploads in this project."}
                    </p>
                  )
                )}
              </>
            )}
          </>
        )}
      </div>
    </div>
  );
}
