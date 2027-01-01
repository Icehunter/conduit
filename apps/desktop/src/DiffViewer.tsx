import { GitAction } from "./Workspace";
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Command, Segment } from "@heroui-pro/react";
import { Button, Chip, Form, Input, Modal, Spinner, Surface, TextField } from "@heroui/react";
import {
  Magnifier,
  Plus,
  FileCode,
  ChevronLeft,
  ChevronRight,
  CodeCompare,
  LayoutColumns,
  LayoutRows,
  Xmark,
} from "@gravity-ui/icons";
import {
  firstLine,
  parsePatch,
  reviewSubject,
  selectedLine,
  splitRows,
  type Line,
  type LineTarget,
} from "./diffReview";
import { request } from "./api";

interface Patch {
  staged: string;
  unstaged: string;
  untracked?: boolean;
  binary?: boolean;
}

const gutterClass =
  "min-w-14 shrink-0 select-none bg-surface-secondary px-2 text-end tabular-nums data-old:cursor-pointer data-new:cursor-pointer data-old:hover:bg-accent-soft data-new:hover:bg-accent-soft data-selected:bg-accent data-selected:hover:bg-accent data-selected:text-accent-foreground";

function Code({ line, side }: { line?: Line; side?: "left" | "right" }) {
  return (
    <Surface
      variant="transparent"
      data-kind={line?.kind}
      className="flex min-w-0 data-[kind=add]:bg-success-soft data-[kind=remove]:bg-danger-soft has-data-selected:outline has-data-selected:-outline-offset-1 has-data-selected:outline-accent"
    >
      {side !== "right" && (
        <span
          aria-hidden
          className={gutterClass}
          data-old={line?.old}
          title={line?.old ? "Comment on old line " + line.old : undefined}
        >
          {line?.old}
        </span>
      )}
      {side !== "left" && (
        <span
          aria-hidden
          className={gutterClass}
          data-new={line?.new}
          title={line?.new ? "Comment on new line " + line.new : undefined}
        >
          {line?.new}
        </span>
      )}
      <code className="min-w-0 px-2">{line?.raw}</code>
    </Surface>
  );
}

const PatchBody = memo(function PatchBody({
  patch,
  split,
  target,
  onLine,
  hunkAction,
}: {
  patch: ReturnType<typeof parsePatch>;
  split: boolean;
  target?: LineTarget;
  onLine: (target: LineTarget) => void;
  hunkAction?: (number: number) => React.ReactNode;
}) {
  const { rows } = patch;
  const region = useRef<HTMLDivElement>(null);
  // Keep the 3,000-line tree stable while typing or jumping between lines.
  useEffect(() => {
    if (!target) return;
    const gutter = region.current?.querySelector<HTMLElement>(
      "[data-" + target.side + '="' + target.number + '"]',
    );
    if (!gutter) return;
    gutter.dataset.selected = "";
    gutter.scrollIntoView({ block: "nearest" });
    return () => {
      delete gutter.dataset.selected;
    };
  }, [target, split]);
  const meta = useCallback(
    (line: Line, key: number) => (
      <Surface key={key} variant="secondary" className="flex items-center gap-2 px-2">
        <span className="min-w-0 flex-1">{line.raw}</span>
        {line.hunk && hunkAction?.(line.hunk)}
      </Surface>
    ),
    [hunkAction],
  );
  const content = useMemo(
    () =>
      split
        ? splitRows(rows).map(({ left, right }, i) =>
            left?.kind === "meta" ? (
              meta(left, i)
            ) : (
              <div className="grid grid-cols-2 divide-x divide-border" key={i}>
                <Code line={left} side="left" />
                <Code line={right} side="right" />
              </div>
            ),
          )
        : rows.map((line, i) => (line.kind === "meta" ? meta(line, i) : <Code line={line} key={i} />)),
    [rows, split, meta],
  );
  return (
    <Surface
      ref={region}
      tabIndex={0}
      role="region"
      aria-label="Code changes"
      className="overflow-auto overscroll-contain rounded-field border border-border font-mono text-sm leading-relaxed whitespace-pre-wrap wrap-anywhere"
      dir="ltr"
      onClick={(event) => {
        if (!(event.target instanceof HTMLElement)) return;
        const { old, new: after } = event.target.dataset;
        if (old) onLine({ side: "old", number: old });
        else if (after) onLine({ side: "new", number: after });
      }}
    >
      {content}
    </Surface>
  );
});

interface FileProps {
  onChange: () => void;
  cwd: string;
  path: string;
  split: boolean;
  comments: Record<string, string>;
  update: (key: string, value: string) => void;
  add: (text: string) => void;
}

function FileChanges({ onChange, cwd, path, split, comments, update, add }: FileProps) {
  const input = useRef<HTMLInputElement>(null);
  const [comparison, setComparison] = useState<"work" | "index">();
  const [target, setTarget] = useState<LineTarget>();
  const chooseLine = useCallback((line: LineTarget) => {
    setTarget(line);
    input.current?.focus();
  }, []);
  const [patch, setPatch] = useState<Patch>();
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    let current = true;
    setError("");
    request<Patch>("/api/context/diff?" + new URLSearchParams({ cwd, path }), undefined, 7500)
      .then((p) => {
        if (current) setPatch(p);
      })
      .catch((e) => {
        if (current) setError(e instanceof Error ? e.message : String(e));
      });
    return () => {
      current = false;
    };
  }, [cwd, path, revision]);
  const active =
    patch?.unstaged && patch.staged ? (comparison ?? "work") : patch?.unstaged ? "work" : "index";
  const label = active === "index" ? "Staged" : patch?.untracked ? "Untracked" : "Unstaged";
  const text = active === "index" ? patch?.staged : patch?.unstaged;
  const parsed = useMemo(() => parsePatch(text ?? ""), [text]);
  const canUpdate = !!text && !patch?.binary && !text.includes("Binary files ") && !parsed.truncated;
  const refresh = useCallback(
    (keep?: "work" | "index") => {
      setTarget(undefined);
      setComparison(keep);
      setPatch(undefined);
      setRevision((n) => n + 1);
      onChange();
    },
    [onChange],
  );
  const hunkAction = useCallback(
    (hunk: number) => (
      <GitAction
        options={{
          cwd,
          path,
          expected: text,
          hunk,
          action: active === "work" ? "stage-hunk" : "unstage-hunk",
        }}
        label={(active === "work" ? "Stage" : "Unstage") + " hunk " + hunk}
        complete={() => refresh(active)}
      />
    ),
    [cwd, path, text, active, refresh],
  );
  const before = useMemo(() => firstLine(parsed.rows, "old"), [parsed]);
  const after = useMemo(() => firstLine(parsed.rows, "new"), [parsed]);
  const row = useMemo(() => selectedLine(parsed.rows, target), [parsed, target]);
  const invalid = !!target && !row;
  const key = JSON.stringify([cwd, path, target && label, target?.side, target?.number]);
  const comment = comments[key] ?? "";
  const subject = reviewSubject(path, label, target);
  return (
    <>
      <Modal.Body className="flex flex-col gap-2 text-foreground">
        {error ? (
          <div role="alert" className="flex items-center gap-2">
            {error}
            <Button size="sm" variant="secondary" onPress={() => setRevision((n) => n + 1)}>
              Retry
            </Button>
          </div>
        ) : !patch ? (
          <Spinner size="sm" aria-label="Loading changes" />
        ) : !patch.staged && !patch.unstaged ? (
          <p role="status">
            {patch.binary
              ? "Binary file. Text preview unavailable."
              : patch.untracked
                ? "Empty file"
                : "No changes to display."}
          </p>
        ) : (
          <>
            <div className="flex shrink-0 flex-wrap items-center gap-2 text-xs text-foreground">
              {patch.unstaged && patch.staged ? (
                <Segment
                  size="sm"
                  aria-label="Git comparison"
                  selectedKey={active}
                  onSelectionChange={(id) => {
                    setComparison(id === "index" ? "index" : "work");
                    setTarget(undefined);
                  }}
                >
                  <Segment.Item className="text-foreground" id="work">
                    Unstaged
                  </Segment.Item>
                  <Segment.Item className="text-foreground" id="index">
                    Staged
                  </Segment.Item>
                </Segment>
              ) : (
                <Chip size="sm" variant="soft">
                  {label}
                </Chip>
              )}
              {canUpdate && (
                <GitAction
                  key={active}
                  options={{ cwd, path, expected: text, action: active === "work" ? "stage" : "unstage" }}
                  label={active === "work" ? "Stage file" : "Unstage file"}
                  complete={() => refresh()}
                />
              )}
              <Chip size="sm" variant="soft" color="success" aria-label={parsed.additions + " added lines"}>
                +{parsed.additions}
              </Chip>
              <Chip size="sm" variant="soft" color="danger" aria-label={parsed.deletions + " removed lines"}>
                −{parsed.deletions}
              </Chip>
              {parsed.truncated && "Preview limited to 3,000 lines"}
              {parsed.additions + parsed.deletions > 0 && (
                <span className="ml-auto max-md:hidden">Select a line number to comment</span>
              )}
            </div>
            <PatchBody
              key={active}
              patch={parsed}
              split={split}
              target={row && target}
              onLine={chooseLine}
              hunkAction={
                canUpdate && parsed.hunks > 1 && /^index .* 100(?:644|755)$/m.test(text)
                  ? hunkAction
                  : undefined
              }
            />
          </>
        )}
      </Modal.Body>
      <Modal.Footer className="max-md:mt-2">
        <Form
          aria-label="Review changes"
          className="flex min-w-0 flex-1 flex-wrap items-center gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            if (invalid || !comment.trim()) return;
            update(key, "");
            add(subject + " — " + comment.trim());
          }}
        >
          {(before || after) && (
            <div className="flex min-w-0 flex-wrap items-center gap-2 max-md:basis-full">
              <Segment
                size="sm"
                className="shrink-0"
                aria-label="Note target"
                selectedKey={target?.side ?? "file"}
                onSelectionChange={(side) => {
                  if (side === "old" || side === "new") {
                    setTarget({ side, number: String(side === "old" ? before : after) });
                  } else setTarget(undefined);
                }}
              >
                <Segment.Item className="text-foreground" id="file">
                  Whole file
                </Segment.Item>
                {before && (
                  <Segment.Item className="text-foreground" id="old">
                    Old line
                  </Segment.Item>
                )}
                {after && (
                  <Segment.Item className="text-foreground" id="new">
                    New line
                  </Segment.Item>
                )}
              </Segment>
              {target && (
                <TextField
                  aria-label="Line number"
                  className="w-20 min-w-16"
                  isInvalid={invalid}
                  value={target.number}
                  onChange={(number) => setTarget({ ...target, number })}
                >
                  <Input className="px-2" inputMode="numeric" placeholder="Line" maxLength={10} />
                </TextField>
              )}
            </div>
          )}
          <TextField
            className="min-w-0 flex-1"
            aria-label="Review note"
            value={comment}
            onChange={(value) => update(key, value)}
            isDisabled={invalid}
          >
            <Input
              ref={input}
              placeholder={target ? "Ask about this line…" : "Ask about this file or describe a change…"}
            />
          </TextField>
          <Button type="submit" size="sm" isDisabled={invalid || !comment.trim()}>
            <Plus aria-hidden />
            Add to draft
          </Button>
          <span className={invalid ? "basis-full text-xs" : "sr-only"} role="status">
            {invalid ? "Choose a line shown in this diff." : target && subject + " " + row?.raw.slice(0, 160)}
          </span>
        </Form>
      </Modal.Footer>
    </>
  );
}

interface DiffProps {
  onChange: () => void;
  cwd: string;
  paths: string[];
  path?: string;
  select: (path?: string) => void;
  onComment: (text: string) => void;
}

export default function DiffViewer({ onChange, cwd, paths, path, select, onComment }: DiffProps) {
  const [comments, setComments] = useState<Record<string, string>>({});
  const [split, setSplit] = useState(false);
  const [finding, setFinding] = useState(false);
  const index = paths.indexOf(path ?? "");
  return (
    <Modal.Backdrop
      variant="blur"
      isOpen={index >= 0}
      onOpenChange={(next) => {
        if (!next) {
          setFinding(false);
          select();
        }
      }}
    >
      <Modal.Container placement="center" scroll="inside" size="lg">
        <Modal.Dialog className="h-full max-w-7xl max-md:p-3">
          <Button
            slot="close"
            variant="ghost"
            isIconOnly
            size="sm"
            className="absolute end-3 top-3 z-10"
            aria-label="Close diff"
          >
            <Xmark aria-hidden />
          </Button>
          <Modal.Header>
            <Modal.Heading className="flex min-w-0 items-center gap-2 pr-9">
              <CodeCompare width={16} height={16} className="shrink-0" aria-hidden />
              <span className="truncate" title={path} aria-live="polite">
                {path}
              </span>
            </Modal.Heading>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                isIconOnly
                size="sm"
                variant="secondary"
                aria-label="Previous file"
                isDisabled={paths.length < 2}
                onPress={() => select(paths[(index + paths.length - 1) % paths.length])}
              >
                <ChevronLeft width={20} height={20} aria-hidden />
              </Button>
              <span className="text-xs tabular-nums">
                File {index + 1} of {paths.length}
              </span>
              <Button
                isIconOnly
                size="sm"
                variant="secondary"
                aria-label="Next file"
                isDisabled={paths.length < 2}
                onPress={() => select(paths[(index + 1) % paths.length])}
              >
                <ChevronRight width={20} height={20} aria-hidden />
              </Button>
              <Button size="sm" variant="secondary" onPress={() => setFinding(true)}>
                <Magnifier aria-hidden />
                Changed files
              </Button>
              {finding && (
                <Command>
                  <Command.Backdrop variant="blur" isOpen onOpenChange={setFinding}>
                    <Command.Container>
                      <Command.Dialog aria-label="Changed files">
                        <Command.InputGroup aria-label="Find a changed file">
                          <Command.InputGroup.Prefix>
                            <Magnifier aria-hidden />
                          </Command.InputGroup.Prefix>
                          <Command.InputGroup.Input placeholder="Find a changed file…" />
                          <Command.InputGroup.ClearButton aria-label="Clear search" />
                        </Command.InputGroup>
                        <Command.List
                          aria-label="Changed paths"
                          renderEmptyState={() => "No matching files"}
                          onAction={(key) => {
                            setFinding(false);
                            select(String(key));
                          }}
                        >
                          {paths.map((name) => (
                            <Command.Item key={name} id={name} textValue={name}>
                              <FileCode aria-hidden />
                              <span className="min-w-0 truncate" title={name}>
                                {name}
                              </span>
                            </Command.Item>
                          ))}
                        </Command.List>
                      </Command.Dialog>
                    </Command.Container>
                  </Command.Backdrop>
                </Command>
              )}
              <Segment
                size="sm"
                className="ml-auto"
                aria-label="Diff layout"
                selectedKey={split ? "split" : "unified"}
                onSelectionChange={(id) => setSplit(id === "split")}
              >
                <Segment.Item className="text-foreground" id="unified">
                  <LayoutRows width={16} height={16} aria-hidden />
                  Unified
                </Segment.Item>
                <Segment.Item className="text-foreground" id="split">
                  <LayoutColumns width={16} height={16} aria-hidden />
                  Split
                </Segment.Item>
              </Segment>
            </div>
          </Modal.Header>
          {path && (
            <FileChanges
              onChange={onChange}
              key={JSON.stringify([cwd, path])}
              cwd={cwd}
              path={path}
              split={split}
              comments={comments}
              update={(key, value) => setComments((prev) => ({ ...prev, [key]: value }))}
              add={(text) => {
                onComment(text);
                select();
              }}
            />
          )}
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
