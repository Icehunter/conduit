import { useEffect, useState } from "react";
import { Segment, ListView } from "@heroui-pro/react";
import { Button, Chip, Label, Modal, NumberField, TextArea, TextField } from "@heroui/react";
import { Clock } from "@gravity-ui/icons";
import type { useChat } from "./useChat";
import { useChatLabel } from "./History";

export type Scheduled = { id: string; content: string; due: number; plan?: boolean; failure?: string };

type Props = {
  chat: ReturnType<typeof useChat>;
  open: boolean;
  onClose: () => void;
  item: Scheduled | null;
  pending: boolean;
  error: string;
  change: (content: string, delayMinutes: number) => void;
};

const starters = [
  ["Check progress", "Check the current task and summarize progress, blockers and next steps."],
  ["Review changes", "Review the current changes for regressions and report what still needs testing."],
  ["Summarize", "Summarize the decisions in this chat and list any unfinished work."],
];

export default function Nero({ chat, open, onClose, item, pending, error, change }: Props) {
  const [content, setContent] = useState("");
  useEffect(() => {
    if (item) setContent("");
  }, [item?.id]);
  const [delay, setDelay] = useState("15");
  const [custom, setCustom] = useState(90);
  const minutes = delay === "custom" ? custom : Number(delay);
  const valid = Number.isInteger(minutes) && minutes >= 1 && minutes <= 1440;
  const tooLong = new TextEncoder().encode(content.trim()).length > 32768;
  const label = useChatLabel(chat.session);
  const recent = chat.history.filter((row) => !row.remote && !row.readOnly).slice(0, 5);
  const canSchedule = chat.session && !chat.session.readOnly && !chat.session.remote;
  return (
    <Modal.Backdrop
      variant="blur"
      isOpen={open}
      onOpenChange={(next) => {
        if (!next && !pending) onClose();
      }}
    >
      <Modal.Container placement="center" size="lg">
        <Modal.Dialog>
          <Modal.Header>
            <Modal.Heading>Nero · {item ? "Follow-up" : "Schedule follow-up"}</Modal.Heading>
            {canSchedule && (
              <p className="truncate text-sm text-muted" title={label}>
                {label}
              </p>
            )}
          </Modal.Header>
          <Modal.Body>
            <div className="flex w-full min-w-0 flex-col gap-5 py-2">
              {!canSchedule ? (
                <>
                  <p>Open a local chat or send your first message to schedule a follow-up.</p>
                  {recent.length > 0 && (
                    <ListView
                      aria-label="Recent local chats"
                      onAction={(id) => {
                        const target = recent.find((row) => row.id === id);
                        if (target) void chat.resume(target);
                      }}
                    >
                      {recent.map((row) => (
                        <ListView.Item key={row.id} id={row.id} textValue={row.title || "Untitled chat"}>
                          <ListView.ItemContent>
                            <ListView.Title className="truncate">
                              {row.title || "Untitled chat"}
                            </ListView.Title>
                            <ListView.Description>
                              {new Date(row.updatedAt).toLocaleString()}
                            </ListView.Description>
                          </ListView.ItemContent>
                        </ListView.Item>
                      ))}
                    </ListView>
                  )}
                </>
              ) : item ? (
                <>
                  <div className="flex flex-wrap items-center gap-2">
                    <Chip color={item.failure ? "danger" : "accent"}>
                      {item.failure ? "Failed" : "Scheduled"}
                    </Chip>
                    <time dateTime={new Date(item.due).toISOString()}>
                      {new Date(item.due).toLocaleString()}
                    </time>
                  </div>
                  <p className="max-h-48 overflow-auto whitespace-pre-wrap wrap-anywhere">{item.content}</p>
                  {item.failure && <p role="alert">{item.failure}</p>}
                </>
              ) : (
                <>
                  <div className="grid min-w-0 grid-cols-1 gap-2">
                    <TextField
                      fullWidth
                      value={content}
                      onChange={setContent}
                      isReadOnly={pending}
                      isInvalid={tooLong}
                    >
                      <Label>Follow-up message</Label>
                      <TextArea className="w-full" rows={4} placeholder="What should Conduit do later?" />
                    </TextField>
                    {tooLong && <p role="alert">Shorten your message to 32 KiB or less.</p>}
                    <div className="flex flex-wrap gap-2">
                      {starters.map(([name, starter]) => (
                        <Button
                          key={name}
                          size="sm"
                          variant="tertiary"
                          isDisabled={pending}
                          onPress={() => setContent((text) => (text ? text + "\n" + starter : starter))}
                        >
                          {name}
                        </Button>
                      ))}
                    </div>
                  </div>
                  <div className="grid min-w-0 grid-cols-1 gap-2">
                    <span className="flex items-center gap-2 text-sm font-medium">
                      <Clock aria-hidden /> Send after
                    </span>
                    <Segment
                      size="sm"
                      className="w-full min-w-0"
                      aria-label="Send after"
                      selectedKey={delay}
                      isDisabled={pending}
                      onSelectionChange={(key) => setDelay(String(key))}
                    >
                      {["1", "5", "15", "30", "60", "custom"].map((value) => (
                        <Segment.Item
                          key={value}
                          id={value}
                          className={
                            value === "custom"
                              ? "w-auto shrink-0 px-2 text-foreground"
                              : "min-w-0 flex-1 px-1 text-foreground"
                          }
                          aria-label={
                            value === "custom" ? "Custom" : value === "1" ? "1 minute" : value + " minutes"
                          }
                        >
                          {value === "custom" ? "Custom" : value === "60" ? "1h" : value + "m"}
                        </Segment.Item>
                      ))}
                    </Segment>
                    {delay === "custom" && (
                      <NumberField
                        minValue={1}
                        maxValue={1440}
                        value={custom}
                        onChange={setCustom}
                        isDisabled={pending}
                      >
                        <Label>Delay in minutes</Label>
                        <NumberField.Group>
                          <NumberField.DecrementButton />
                          <NumberField.Input />
                          <NumberField.IncrementButton />
                        </NumberField.Group>
                      </NumberField>
                    )}
                  </div>
                </>
              )}
              {canSchedule && !item?.failure && (
                <p className="text-sm text-muted">
                  {(item ? item.plan : chat.plan) && "Plan mode. "}
                  Nero sends once in this chat using the model selected at send time. Busy chats queue the
                  message. Stopping the chat or quitting Conduit cancels it.
                </p>
              )}
              {error && <p role="alert">{error}</p>}
            </div>
          </Modal.Body>
          <Modal.Footer>
            <Button variant="ghost" isDisabled={pending} onPress={onClose}>
              Close
            </Button>
            {canSchedule && (
              <Button
                variant={item ? "danger-soft" : "primary"}
                isDisabled={pending || (!item && (!content.trim() || tooLong || !valid))}
                onPress={() => change(content.trim(), minutes)}
              >
                {item ? (item.failure ? "Dismiss" : "Cancel follow-up") : "Schedule"}
              </Button>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
