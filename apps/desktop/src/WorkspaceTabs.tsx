import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import { Reveal } from "./workspaceMotion";
import { useState } from "react";
import { Button, Popover } from "@heroui/react";
import { Segment } from "@heroui-pro/react";
import {
  FolderOpen,
  Globe,
  LayoutList,
  Pin,
  PinFill,
  Plus,
  Smartphone,
  Terminal,
  Wrench,
  Xmark,
} from "@gravity-ui/icons";

export const views = {
  summary: ["Summary", LayoutList],
  files: ["Files", FolderOpen],
  tools: ["Tools", Wrench],
  terminal: ["Terminal", Terminal],
  browser: ["Browser", Globe],
  simulator: ["iOS Simulator", Smartphone],
} as const;
export type ContextTab = keyof typeof views;
const choices = (Object.keys(views) as ContextTab[]).filter((id) => id !== "summary");
const defaults: ContextTab[] = ["files", "tools"];
const key = "conduit.workspace.pins.v1";
function readPins(): ContextTab[] {
  try {
    const ids = JSON.parse(localStorage.getItem(key) ?? "null");
    if (Array.isArray(ids)) return choices.filter((id) => ids.includes(id));
  } catch {
    /* Storage may be disabled. */
  }
  return defaults;
}
export function WorkspaceTabs({
  tab,
  select,
  opened,
  close,
}: {
  tab: ContextTab;
  select: (id: ContextTab) => void;
  opened: ContextTab[];
  close: () => void;
}) {
  const reduced = useReducedMotion();
  const [pins, setPins] = useState(readPins);
  const [visible, show] = useState(false);
  function save(ids: ContextTab[]) {
    setPins(ids);
    try {
      localStorage.setItem(key, JSON.stringify(ids));
    } catch {
      /* Keep in memory. */
    }
  }
  const tabs: ContextTab[] = [
    "summary",
    ...choices.filter((id) => pins.includes(id) || opened.includes(id) || tab === id),
  ];
  return (
    <div className="mx-3 flex shrink-0 items-center gap-1">
      <Segment
        aria-label="Context views"
        selectedKey={tab}
        onSelectionChange={(v) => select(v as ContextTab)}
        className="min-w-0 flex-1 overflow-x-auto"
        size="sm"
      >
        {tabs.map((id) => {
          const [name, Icon] = views[id];
          return (
            <Segment.Item className="min-w-8 flex-1 text-foreground" id={id} key={id} aria-label={name}>
              {tabs.length <= 3 && name.length <= 7 ? (
                name
              ) : (
                <span title={name}>
                  <Icon aria-hidden />
                </span>
              )}
            </Segment.Item>
          );
        })}
      </Segment>
      <AnimatePresence initial={false}>
        {opened.includes(tab) && (
          <Reveal horizontal className="shrink-0">
            <Button
              size="sm"
              isIconOnly
              variant="tertiary"
              aria-label={"Close " + views[tab][0] + " tab"}
              onPress={close}
            >
              <Xmark />
            </Button>
          </Reveal>
        )}
      </AnimatePresence>
      <Popover isOpen={visible} onOpenChange={show}>
        <Button size="sm" isIconOnly variant="secondary" aria-label="Open workspace tab">
          <Plus />
        </Button>
        <Popover.Content placement="bottom end">
          <Popover.Dialog aria-label="Workspace tabs" className="grid w-60 gap-1">
            <Popover.Heading>Workspace tabs</Popover.Heading>
            {choices.map((id) => {
              const [name, Icon] = views[id];
              const pinned = pins.includes(id);
              return (
                <div key={id} className="flex items-center gap-1">
                  <Button
                    size="sm"
                    className="flex-1 justify-start"
                    variant={tab === id ? "secondary" : "tertiary"}
                    onPress={() => {
                      show(false);
                      select(id);
                    }}
                  >
                    <Icon />
                    {name}
                  </Button>
                  <Button
                    size="sm"
                    isIconOnly
                    variant="ghost"
                    aria-label={(pinned ? "Unpin " : "Pin ") + name}
                    onPress={() => save(pinned ? pins.filter((p) => p !== id) : [...pins, id])}
                  >
                    <motion.span
                      key={String(pinned)}
                      className="flex"
                      initial={reduced ? false : { scale: 0.7, rotate: -18 }}
                      animate={{ scale: 1, rotate: 0 }}
                      transition={{ duration: 0.16 }}
                    >
                      {pinned ? <PinFill /> : <Pin />}
                    </motion.span>
                  </Button>
                </div>
              );
            })}
            <Button size="sm" variant="secondary" onPress={() => save(defaults)}>
              Reset pinned tabs
            </Button>
          </Popover.Dialog>
        </Popover.Content>
      </Popover>
    </div>
  );
}
