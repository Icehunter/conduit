import { runWorkspace, staticHTML } from "./Workspace";
import { FileTree, Segment } from "@heroui-pro/react";
import { useEffect, useState } from "react";
import { Button, TextArea, Modal, SearchField, Spinner, Surface } from "@heroui/react";
import {
  FileCode,
  FloppyDisk,
  FolderOpen,
  Pencil,
  Xmark,
  FileText,
  Folder,
  Paperclip,
  ArrowsRotateRight,
} from "@gravity-ui/icons";
import { request } from "./api";

type FolderListing = { entries: { name: string; directory: boolean }[]; limited: boolean };
type FolderState = FolderListing | { error: string };
async function loadFolder(cwd: string, path: string): Promise<FolderState> {
  try {
    const result = await request<FolderListing | { text: string }>(
      "/api/context/files?" + new URLSearchParams({ cwd, path }),
      undefined,
      8000,
    );
    return "entries" in result ? result : { error: "Folder changed. Refresh files." };
  } catch (e) {
    return { error: String(e) };
  }
}

function ProjectTree({ cwd, open }: { cwd: string; open: (path: string) => void }) {
  const [search, setSearch] = useState("");
  const [expanded, setExpanded] = useState(new Set<string>());
  const [folders, setFolders] = useState(new Map<string, FolderState>());
  const [revision, refresh] = useState(0);
  useEffect(() => {
    if (!cwd) return;
    let current = true;
    void loadFolder(cwd, "").then((root) => {
      if (current) setFolders(new Map([["", root]]));
    });
    return () => {
      current = false;
    };
  }, [cwd, revision]);

  function expand(keys: Set<string>) {
    setExpanded(keys);
    for (const path of keys) {
      if (expanded.has(path) || folders.has(path)) continue;
      const root = folders.get("");
      void loadFolder(cwd, path).then((listing) => {
        setFolders((prev) => (prev.get("") === root ? new Map(prev).set(path, listing) : prev));
      });
    }
  }

  function item(path: string, name: string, directory: boolean) {
    return (
      <FileTree.Item
        key={path}
        id={path}
        title={<span title={path}>{name}</span>}
        textValue={name}
        icon={
          directory ? (
            ({ isExpanded }) => (isExpanded ? <FolderOpen aria-hidden /> : <Folder aria-hidden />)
          ) : /\.(html?|css|[jt]sx?|go|rs|py|json|sh)$/i.test(name) ? (
            <FileCode aria-hidden />
          ) : (
            <FileText aria-hidden />
          )
        }
        onAction={directory ? undefined : () => open(path)}
      >
        {directory && children(path)}
      </FileTree.Item>
    );
  }
  const query = search.trim().toLowerCase();
  function children(parent: string): React.ReactElement[] {
    const folder = folders.get(parent);
    const status = (message: string) => (
      <FileTree.Item key={parent + "/"} id={parent + "/"} isDisabled title={message} />
    );
    if (!folder || (parent && !expanded.has(parent))) return [status("Loading…")];
    if ("error" in folder) return [status(folder.error)];
    if (!folder.entries.length) return [status("Empty folder")];
    const rows = folder.entries.flatMap((entry) => {
      const path = parent ? parent + "/" + entry.name : entry.name;
      if (query && !path.toLowerCase().includes(query) && !(entry.directory && expanded.has(path))) return [];
      return [item(path, entry.name, entry.directory)];
    });
    if (folder.limited) rows.push(status("Showing the first 2,000 entries"));
    if (!rows.length && parent) rows.push(status("No matching files"));
    return rows;
  }
  const root = folders.get("");
  const rows = children("");
  return (
    <>
      <header className="mb-2 flex items-center gap-2">
        <h3 className="flex-1 font-medium">Project files</h3>
        <Button size="sm" variant="secondary" isDisabled={!expanded.size} onPress={() => expand(new Set())}>
          Collapse all
        </Button>
        <Button
          isIconOnly
          variant="secondary"
          size="sm"
          aria-label="Refresh files"
          isDisabled={!cwd}
          onPress={() => {
            setExpanded(new Set());
            setFolders(new Map());
            refresh((n) => n + 1);
          }}
        >
          <ArrowsRotateRight aria-hidden />
        </Button>
      </header>
      <SearchField aria-label="Filter files" value={search} onChange={setSearch} className="mb-2 w-full">
        <SearchField.Group className="w-full min-w-0">
          <SearchField.SearchIcon />
          <SearchField.Input placeholder="Filter expanded folders…" />
          <SearchField.ClearButton />
        </SearchField.Group>
      </SearchField>
      {!cwd ? (
        <p>Choose a project folder</p>
      ) : !root ? (
        <Spinner size="sm" aria-label="Loading files" />
      ) : "error" in root ? (
        <p role="alert">{root.error}</p>
      ) : !root.entries.length || !rows.length ? (
        <p role="status">{query ? "No matching files" : "This folder is empty"}</p>
      ) : (
        <FileTree
          aria-label="Project files"
          size="sm"
          expandedKeys={expanded}
          onExpandedChange={(keys) => expand(new Set(Array.from(keys, String)))}
        >
          {rows}
        </FileTree>
      )}
    </>
  );
}

export default function ProjectFiles({ cwd, attach }: { cwd: string; attach: (file: File) => void }) {
  const [target, setFile] = useState("");
  const [mode, setMode] = useState("view");
  const [draft, setDraft] = useState("");
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [content, setContent] = useState<string>();
  const [error, setError] = useState("");
  useEffect(() => {
    let active = true;
    setError("");
    setContent(undefined);
    if (cwd && target)
      void request<FolderListing | { text: string }>(
        "/api/context/files?" + new URLSearchParams({ cwd, path: target }),
        undefined,
        8000,
      )
        .then((value) => {
          if (!active) return;
          if ("text" in value) {
            setContent(value.text);
            setDraft(value.text);
            setMode("view");
            setSaveError("");
          } else setError("File changed. Refresh files.");
        })
        .catch((e) => {
          if (active) setError(String(e));
        });
    return () => {
      active = false;
    };
  }, [cwd, target]);
  const dirty = content !== undefined && draft !== content;
  return (
    <section aria-label="Browse project" className="py-3 wrap-anywhere">
      <ProjectTree cwd={cwd} open={setFile} />
      {target && (
        <Modal.Backdrop
          variant="blur"
          isDismissable={!dirty && !saving}
          isKeyboardDismissDisabled={dirty || saving}
          isOpen
          onOpenChange={(v) => {
            if (!v && !dirty && !saving) setFile("");
          }}
        >
          <Modal.Container size="lg" placement="center">
            <Modal.Dialog aria-label="File preview">
              <Button
                slot="close"
                isDisabled={dirty || saving}
                variant="ghost"
                isIconOnly
                size="sm"
                className="absolute end-3 top-3 z-10"
                aria-label="Close preview"
              >
                <Xmark aria-hidden />
              </Button>
              <Modal.Header>
                <Modal.Heading className="max-w-full break-all pr-8">{target}</Modal.Heading>
                {content !== undefined && (
                  <Segment
                    aria-label="File view"
                    size="sm"
                    selectedKey={mode}
                    onSelectionChange={(k) => setMode(String(k))}
                  >
                    <Segment.Item id="view">Original</Segment.Item>
                    <Segment.Item id="edit">
                      <Pencil aria-hidden />
                      Edit
                    </Segment.Item>
                    {/\.html?$/i.test(target) && <Segment.Item id="preview">Static preview</Segment.Item>}
                  </Segment>
                )}
              </Modal.Header>
              <Modal.Body className="text-foreground">
                {error ? (
                  <p role="alert">{error}</p>
                ) : content === undefined ? (
                  <Spinner aria-label="Loading file preview" />
                ) : mode === "edit" ? (
                  <TextArea
                    aria-label="Edit file contents"
                    className="h-[48dvh] w-full font-mono text-sm"
                    spellCheck={false}
                    disabled={saving}
                    value={draft}
                    onChange={(e) =>
                      setDraft(/\r\n/.test(content) ? e.target.value.replace(/\n/g, "\r\n") : e.target.value)
                    }
                  />
                ) : mode === "preview" ? (
                  <iframe
                    title="Static HTML preview"
                    sandbox=""
                    referrerPolicy="no-referrer"
                    srcDoc={staticHTML(draft)}
                    className="h-[48dvh] w-full"
                  />
                ) : (
                  <Surface
                    variant="secondary"
                    className="max-h-[56dvh] overflow-auto p-4"
                    tabIndex={0}
                    role="region"
                    aria-label="File contents"
                  >
                    <pre className="text-xs">{content || "Empty file"}</pre>
                  </Surface>
                )}
                {saveError && <p role="alert">{saveError}</p>}
              </Modal.Body>
              <Modal.Footer>
                {dirty ? (
                  <>
                    <Button
                      variant="secondary"
                      isDisabled={saving}
                      onPress={() => {
                        setDraft(content);
                        setSaveError("");
                        setMode("view");
                      }}
                    >
                      Discard changes
                    </Button>
                    <Button
                      isDisabled={saving}
                      onPress={async () => {
                        setSaving(true);
                        try {
                          await runWorkspace({
                            cwd,
                            path: target,
                            expected: content,
                            text: draft,
                            action: "save",
                          });
                          setContent(draft);
                          setMode("view");
                          setSaveError("");
                        } catch (e) {
                          setSaveError(String(e));
                        } finally {
                          setSaving(false);
                        }
                      }}
                    >
                      <FloppyDisk aria-hidden />
                      Save file
                    </Button>
                  </>
                ) : (
                  <>
                    <Button variant="secondary" onPress={() => setFile("")}>
                      Close
                    </Button>
                    <Button
                      isDisabled={content === undefined}
                      onPress={() => {
                        if (content === undefined) return;
                        attach(new File([content], target, { type: "text/plain" }));
                        setFile("");
                      }}
                    >
                      <Paperclip aria-hidden />
                      Attach to draft
                    </Button>
                  </>
                )}
              </Modal.Footer>
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>
      )}
    </section>
  );
}
