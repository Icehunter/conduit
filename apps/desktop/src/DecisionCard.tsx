import { ApprovalCard } from "@heroui-pro/react";
import { Button, Input, ScrollShadow } from "@heroui/react";
import { useState } from "react";
import type { useChat } from "./useChat";

export interface Decision {
  runId: string;
  kind: "question" | "plan" | "edit" | "council";
  text: string;
  multi?: boolean;
  options?: { label: string; value?: string; description?: string }[];
}

export function DecisionCard({ chat }: { chat: ReturnType<typeof useChat> }) {
  const [feedback, setFeedback] = useState("");
  const approval = chat.approval;
  const decision = approval?.decision;
  if (!approval || !decision) return null;
  const { kind, text, options, multi } = decision;
  const id = approval.requestId;
  const disabled = chat.answering;
  const question = kind === "question";
  return (
    <ApprovalCard
      role="region"
      aria-label="Decision needed"
      className="max-h-[42dvh] overflow-auto"
      questions={[
        {
          id,
          title: question
            ? text
            : kind === "council"
              ? "Start Council?"
              : kind === "plan"
                ? "Review plan"
                : "Review proposed change",
          selectionMode: multi ? "multiple" : "single",
          allowCustom: question,
          options: options?.map((option, index) => ({ ...option, id: String(index) })),
        },
      ]}
      onSubmit={({ answers }) => {
        if (disabled || !question) return;
        const value = answers[id];
        if (!value) return;
        const picked = value.selected.map((index) => {
          const option = options?.[Number(index)];
          return option?.value || option?.label || "";
        });
        const result = value.custom ? [...(multi ? picked : []), value.custom] : picked;
        if (result.length) void chat.answer("allow", result);
      }}
    >
      <ApprovalCard.Header>
        <ApprovalCard.Title />
      </ApprovalCard.Header>
      {question ? (
        <ApprovalCard.Content>
          <ApprovalCard.Options />
          <ApprovalCard.CustomInput aria-label="Your answer" placeholder="Type your answer…" />
        </ApprovalCard.Content>
      ) : (
        <ScrollShadow className="min-h-16 overflow-auto">
          <pre className="text-sm whitespace-pre-wrap [overflow-wrap:anywhere]">{text}</pre>
        </ScrollShadow>
      )}
      {kind === "plan" && (
        <Input
          aria-label="Revision feedback"
          placeholder="Changes to request…"
          value={feedback}
          onChange={(e) => setFeedback(e.target.value)}
        />
      )}
      <ApprovalCard.Footer>
        <ApprovalCard.Actions>
          <Button
            variant="ghost"
            isDisabled={disabled}
            onPress={() => chat.answer("deny", [], kind === "plan" ? "discuss" : "")}
          >
            {kind === "council" ? "Cancel" : question ? "Dismiss" : kind === "plan" ? "Discuss" : "Reject"}
          </Button>
          {kind === "plan" && feedback.trim() && (
            <Button
              isDisabled={disabled}
              variant="secondary"
              onPress={() => chat.answer("deny", [], feedback.trim())}
            >
              Request changes
            </Button>
          )}
          {question ? (
            <ApprovalCard.Continue isDisabled={disabled} />
          ) : (
            <Button isDisabled={disabled} onPress={() => chat.answer("allow")}>
              {kind === "council"
                ? "Start Council"
                : kind === "plan"
                  ? "Approve with default permissions"
                  : "Accept hunk"}
            </Button>
          )}
        </ApprovalCard.Actions>
      </ApprovalCard.Footer>
    </ApprovalCard>
  );
}
