import { useState } from "react";
import { InlineSelect, Loader } from "@heroui-pro/react";
import { Button, Form, Input, Label, ListBox, Modal, TextField, Tooltip } from "@heroui/react";
import { Plus, Power } from "@gravity-ui/icons";
import { invoke } from "@tauri-apps/api/core";

type Option = { id: string; name: string };
type Runtime = Option & { models: Option[] };

function Choice({
  label,
  options,
  selected,
  select,
}: {
  label: string;
  options: Option[];
  selected: string;
  select: (id: string) => void;
}) {
  return (
    <InlineSelect
      aria-label={label}
      className="w-full"
      value={selected}
      onChange={(id) => {
        if (id) select(String(id));
      }}
    >
      <Label>{label}</Label>
      <InlineSelect.Trigger className="w-full justify-between">
        <InlineSelect.Value className="min-w-0 flex-1 truncate" />
        <InlineSelect.Indicator />
      </InlineSelect.Trigger>
      <InlineSelect.Popover placement="bottom start">
        <ListBox>
          {options.map(({ id, name }) => (
            <ListBox.Item key={id} id={id} textValue={name}>
              <span className="flex-1">{name}</span>
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </InlineSelect.Popover>
    </InlineSelect>
  );
}

export function AddDevice({ onCreated }: { onCreated: (id: string) => void }) {
  const [open, setOpen] = useState(false);
  const [catalog, setCatalog] = useState<Runtime[]>([]);
  const [runtime, setRuntime] = useState<Runtime>();
  const [model, setModel] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  function changeRuntime(entry: Runtime) {
    setRuntime(entry);
    setModel(entry.models[0].id);
  }
  async function show() {
    setOpen(true);
    setName("");
    setError("");
    setRuntime(undefined);
    try {
      const items = await invoke<Runtime[]>("simulator_catalog");
      if (!items.length) throw new Error("Install an iOS simulator runtime in Xcode first.");
      setCatalog(items);
      changeRuntime(items[0]);
    } catch (reason) {
      setError(String(reason));
    }
  }
  async function create() {
    if (!runtime || busy || !name.trim()) return;
    setBusy(true);
    setError("");
    try {
      const id = await invoke<string>("simulator_create", { name: name.trim(), runtime: runtime.id, model });
      setOpen(false);
      onCreated(id);
    } catch (reason) {
      setError(String(reason));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <Button size="sm" variant="secondary" onPress={() => void show()}>
        <Plus />
        Add simulator
      </Button>
      <Modal.Backdrop
        variant="blur"
        isOpen={open}
        onOpenChange={(next) => {
          if (!busy) setOpen(next);
        }}
        isDismissable={!busy}
      >
        <Modal.Container size="sm" placement="center">
          <Modal.Dialog>
            <Modal.Header>
              <Modal.Heading>Add simulator</Modal.Heading>
            </Modal.Header>
            <Form
              onSubmit={(event) => {
                event.preventDefault();
                void create();
              }}
            >
              <Modal.Body className="gap-3">
                {runtime ? (
                  <>
                    <TextField isRequired value={name} onChange={setName} isDisabled={busy}>
                      <Label>Simulator name</Label>
                      <Input maxLength={80} placeholder="Development phone" />
                    </TextField>
                    <Choice
                      label="iOS runtime"
                      options={catalog}
                      selected={runtime.id}
                      select={(id) => {
                        const entry = catalog.find((r) => r.id === id);
                        if (entry) changeRuntime(entry);
                      }}
                    />
                    <Choice
                      label="Device model"
                      options={runtime.models}
                      selected={model}
                      select={setModel}
                    />
                    <p className="text-sm text-muted">The new simulator stays off until you boot it.</p>
                  </>
                ) : (
                  !error && <Loader label="Finding compatible devices" />
                )}
                {error && <p role="alert">{error}</p>}
              </Modal.Body>
              <Modal.Footer>
                <Button type="button" variant="ghost" isDisabled={busy} onPress={() => setOpen(false)}>
                  Cancel
                </Button>
                <Button type="submit" isDisabled={!runtime || !name.trim()} isPending={busy}>
                  Create simulator
                </Button>
              </Modal.Footer>
            </Form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </>
  );
}

export function ShutdownDevice({
  token,
  name,
  onShutdown,
  isDisabled,
}: {
  token: string;
  name: string;
  onShutdown: () => void;
  isDisabled: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function shutdown() {
    if (busy || isDisabled) return;
    setBusy(true);
    try {
      await invoke("simulator_shutdown", { token });
      setOpen(false);
      onShutdown();
    } catch (reason) {
      setError(String(reason));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <Tooltip>
        <Button
          isIconOnly
          size="sm"
          aria-label="Shut down simulator"
          variant="secondary"
          isDisabled={isDisabled}
          onPress={() => {
            setError("");
            setOpen(true);
          }}
        >
          <Power />
        </Button>
        <Tooltip.Content>Shut down simulator</Tooltip.Content>
      </Tooltip>
      <Modal.Backdrop
        variant="blur"
        isOpen={open}
        isDismissable={!busy}
        onOpenChange={(next) => {
          if (!busy) setOpen(next);
        }}
      >
        <Modal.Container size="sm" placement="center">
          <Modal.Dialog>
            <Modal.Header>
              <Modal.Heading className="wrap-anywhere">Shut down {name}?</Modal.Heading>
            </Modal.Header>
            <Modal.Body>
              <p>This stops the device and disconnects its preview. Unsaved work in open apps may be lost.</p>
              {error && <p role="alert">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button autoFocus variant="ghost" isDisabled={busy} onPress={() => setOpen(false)}>
                Cancel
              </Button>
              <Button
                variant="danger"
                isPending={busy}
                isDisabled={isDisabled}
                onPress={() => void shutdown()}
              >
                Shut down
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </>
  );
}
