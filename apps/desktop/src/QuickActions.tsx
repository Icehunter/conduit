import { Kbd, ScrollShadow } from "@heroui/react";
import { Command } from "@heroui-pro/react";
import { Magnifier } from "@gravity-ui/icons";
export function QuickActions({
  open,
  setOpen,
  actions,
}: {
  open: boolean;
  setOpen: (open: boolean) => void;
  actions: Record<string, () => void>;
}) {
  // WebKit can miss the exit event when Enter beats the opening animation.
  // Unmount the backdrop immediately so it cannot intercept the next click.
  if (!open) return null;
  return (
    <Command>
      <Command.Backdrop variant="blur" isOpen={open} onOpenChange={setOpen}>
        <Command.Container>
          <Command.Dialog aria-label="Quick actions">
            <Command.InputGroup aria-label="Find a command">
              <Command.InputGroup.Prefix>
                <Magnifier />
              </Command.InputGroup.Prefix>
              <Command.InputGroup.Input placeholder="Find a command…" />
              <Command.InputGroup.ClearButton aria-label="Clear" />
              <Command.InputGroup.Suffix>
                <Kbd>
                  <Kbd.Content className="text-foreground">Esc</Kbd.Content>
                </Kbd>
              </Command.InputGroup.Suffix>
            </Command.InputGroup>
            <ScrollShadow
              role="region"
              aria-label="Quick action results"
              tabIndex={0}
              size={8}
              className="max-h-[min(60dvh,32rem)]"
            >
              <Command.List
                aria-label="Commands"
                className="max-h-none overflow-visible"
                onAction={(key) => {
                  setOpen(false);
                  const action = actions[String(key)];
                  if (action) requestAnimationFrame(() => action());
                }}
              >
                {Object.keys(actions).map((label) => (
                  <Command.Item key={label} id={label} textValue={label}>
                    {label}
                  </Command.Item>
                ))}
              </Command.List>
            </ScrollShadow>
          </Command.Dialog>
        </Command.Container>
      </Command.Backdrop>
    </Command>
  );
}
