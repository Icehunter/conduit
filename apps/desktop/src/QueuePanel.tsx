import { AnimatePresence } from "motion/react";
import { Reveal } from "./workspaceMotion";
import { useState } from "react";
import { ArrowUp, Xmark } from "@gravity-ui/icons";
import { Button, Surface, TextArea } from "@heroui/react";
import { request } from "./api";
import type { useChat } from "./useChat";

type Chat = ReturnType<typeof useChat>;
const marker = "\n\n<file_content path=";
export default function QueuePanel({ chat }: { chat: Chat }) {
  const [editing, setEditing] = useState("");
  const [draft, setDraft] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  if (!chat.session) return null;
  const path = "/api/sessions/" + encodeURIComponent(chat.session.id) + "/queue/";

  async function move(id: string, action: string, content?: string) {
    setPending(true);
    setError("");
    try {
      await request(path + encodeURIComponent(id) + "/move", { action, content }, 5000);
      setEditing("");
    } catch (e) {
      setError(String(e));
    } finally {
      setPending(false);
    }
  }

  return (
    <AnimatePresence initial={false}>
      {!!(chat.queue.length || chat.kept.length) && (
        <Reveal>
          <Surface role="region" className="p-2" aria-label="Queued messages">
            {!!chat.queue.length && (
              <div className="flex flex-wrap items-center justify-between gap-1 text-sm">
                <span role="status">Queued · {chat.queue.length} · Stop clears the queue</span>
                <Button
                  size="sm"
                  variant="secondary"
                  onPress={chat.stopAndKeep}
                  isDisabled={chat.phase !== "running"}
                >
                  Stop and keep drafts
                </Button>
              </div>
            )}
            {error && <p role="alert">{error}</p>}
            <ol className="max-h-[22dvh] overflow-auto text-sm">
              <AnimatePresence initial={false}>
                {chat.queue.map((item, i) => {
                  const text = item.content.split(marker)[0];
                  return (
                    <Reveal row reorder key={item.id} className="flex flex-wrap items-center gap-1 py-1">
                      {editing === item.id ? (
                        <>
                          <TextArea
                            aria-label="Edit follow-up"
                            value={draft}
                            onChange={(e) => setDraft(e.target.value)}
                          />
                          <Button size="sm" variant="ghost" onPress={() => setEditing("")}>
                            Cancel
                          </Button>
                          <Button
                            size="sm"
                            isDisabled={pending || !draft.trim()}
                            onPress={() =>
                              move(item.id, "edit", draft.trim() + item.content.slice(text.length))
                            }
                          >
                            Save
                          </Button>
                        </>
                      ) : (
                        <>
                          <Button
                            size="sm"
                            variant="ghost"
                            className="min-w-20 flex-1 justify-start"
                            aria-label={"Edit queued message " + (i + 1)}
                            onPress={() => {
                              setEditing(item.id);
                              setDraft(text);
                            }}
                          >
                            <span className="truncate">
                              {i + 1}. {item.plan ? "Plan · " : item.steer ? "Steering · " : ""}
                              {text} {item.media?.map(f=>f.name).join(", ")}
                            </span>
                          </Button>
                          {i > 0 && (
                            <Button
                              isIconOnly
                              size="sm"
                              variant="ghost"
                              isDisabled={pending}
                              aria-label={"Move message " + (i + 1) + " up"}
                              onPress={() => move(item.id, "up")}
                            >
                              <ArrowUp />
                            </Button>
                          )}
                          {!item.plan && !item.steer && !item.media?.length && (
                            <Button
                              size="sm"
                              variant="secondary"
                              isDisabled={pending}
                              onPress={() => move(item.id, "steer")}
                              aria-description="Send at the next tool boundary using the current turn’s settings, or run next"
                            >
                              Steer
                            </Button>
                          )}
                          <Button
                            isIconOnly
                            variant="ghost"
                            size="sm"
                            aria-label={"Remove queued message " + (i + 1)}
                            onPress={() => chat.cancelQueued(item.id)}
                          >
                            <Xmark />
                          </Button>
                        </>
                      )}
                    </Reveal>
                  );
                })}
                {chat.kept.map((item) => (
                  <Reveal row reorder key={item.id} className="flex items-center gap-2">
                    <span className="flex-1 truncate">Draft · {item.content.split(marker)[0]} {item.media?.map(f=>f.name).join(", ")}</span>
                    <Button
                      size="sm"
                      variant="secondary"
                      isDisabled={!!chat.draft || !!chat.files.length}
                      onPress={() => chat.restoreItem(item)}
                    >
                      Restore
                    </Button>
                    <Button
                      isIconOnly
                      size="sm"
                      variant="ghost"
                      aria-label="Discard saved draft"
                      onPress={() => chat.restoreItem(item, true)}
                    >
                      <Xmark />
                    </Button>
                  </Reveal>
                ))}
              </AnimatePresence>
            </ol>
          </Surface>
        </Reveal>
      )}
    </AnimatePresence>
  );
}
