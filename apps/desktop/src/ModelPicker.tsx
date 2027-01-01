import { useState } from "react";
import { ChevronDown, Sliders, Thunderbolt } from "@gravity-ui/icons";
import { ListView, ModelSelector, Segment } from "@heroui-pro/react";
import { Button, Label, ScrollShadow, SearchField, Separator } from "@heroui/react";
import type { Model } from "./useChat";

const searchFields = (
  <SearchField.Group>
    <SearchField.SearchIcon />
    <SearchField.Input placeholder="Search models" className="placeholder:text-foreground" />
    <SearchField.ClearButton aria-label="Clear model search" />
  </SearchField.Group>
);

// Role assignments can be empty or contain several Council members. The chat
// selector below uses the same catalog but always selects one model.
export function ModelList({
  models,
  selected,
  onChange,
  multiple = false,
}: {
  models: Model[];
  selected: string[];
  onChange: (keys: string[]) => void;
  multiple?: boolean;
}) {
  const [query, setQuery] = useState("");
  const filter = query.trim().toLowerCase();
  const shown = models.filter((m) => [m.model, m.label, m.group].join(" ").toLowerCase().includes(filter));
  return (
    <>
      <SearchField
        autoFocus
        aria-label="Filter models"
        fullWidth
        value={query}
        onChange={setQuery}
        onSubmit={() => {
          const key = shown[0]?.provider;
          if (!key) return;
          if (!multiple) return onChange([key]);
          onChange(selected.includes(key) ? selected.filter((k) => k !== key) : [...selected, key]);
        }}
      >
        {searchFields}
      </SearchField>
      <ListView
        aria-label="Available models"
        className="mt-2 min-h-0 overflow-y-auto"
        selectionMode={multiple ? "multiple" : "single"}
        disallowEmptySelection={!multiple}
        selectedKeys={selected}
        onSelectionChange={(keys) => {
          const values = keys === "all" ? shown.map((m) => m.provider) : Array.from(keys, String);
          // Keep previously assigned members when filtering the Council list.
          const retained =
            multiple && filter
              ? selected.filter((k) => values.includes(k) || !shown.some((m) => m.provider === k))
              : [];
          onChange([...new Set([...retained, ...values])]);
        }}
        renderEmptyState={() => <p className="text-foreground p-3">No matching models</p>}
      >
        {shown.map((m) => (
          <ListView.Item key={m.provider} id={m.provider} textValue={m.label || m.model}>
            <ListView.ItemContent>
              <ListView.Title title={m.model}>{m.label || m.model}</ListView.Title>
              <ListView.Description className="text-foreground">{m.group}</ListView.Description>
            </ListView.ItemContent>
          </ListView.Item>
        ))}
      </ListView>
    </>
  );
}

export function ModelPicker({
  model,
  models,
  select,
  effort,
  setEffort,
  existing,
  disabled,
  configure,
}: {
  model?: Model;
  models: Model[];
  select: (m: Model) => void;
  effort: string;
  setEffort: (v: string) => void;
  existing: boolean;
  disabled: boolean;
  configure: () => void;
}) {
  const [open, setOpen] = useState(false);
  const options = model?.efforts || [];
  const current = options.includes(effort) ? effort : "";
  const name = model?.label || model?.model || "Default model";
  const catalog = models.map((m) => ({
    id: m.provider || m.model,
    name: m.label && m.label !== m.model ? m.label + " · " + m.model : m.model,
    provider: m.group,
  }));
  return (
    <ModelSelector
      models={catalog}
      value={model?.provider || model?.model || ""}
      isOpen={open}
      onOpenChange={setOpen}
      isDisabled={disabled}
      onChange={(id) => {
        const next = models.find((m) => (m.provider || m.model) === id);
        if (next) select(next);
      }}
      labels={{ searchPlaceholder: "Search models" }}
      className="ml-auto min-w-0 max-w-[min(50vw,22rem)]"
    >
      <ModelSelector.Trigger
        size="sm"
        className="min-w-0"
        aria-label={`Model: ${name}${options.length ? ", " + (current || "Auto") + " effort" : ""}`}
      >
        <span className="truncate">{name}</span>
        {current && <span className="text-foreground capitalize">{current}</span>}
        <ChevronDown aria-hidden />
      </ModelSelector.Trigger>
      <ModelSelector.Popover className="w-96 overflow-y-auto">
        <ModelSelector.Search>{searchFields}</ModelSelector.Search>
        {/* Keep keyboard focus on the selector's search input during arrow navigation. */}
        <ScrollShadow
          aria-label="Model results"
          role="region"
          tabIndex={0}
          size={6}
          className="min-h-18 max-h-64"
        >
          <ModelSelector.List
            title={null}
            className="h-auto max-h-none overflow-visible **:data-[slot=model-selector-group-title]:text-foreground"
          />
        </ScrollShadow>
        {existing && (
          <p className="text-foreground px-2 py-1 text-xs">
            Your next message includes this chat’s history for the selected provider.
          </p>
        )}
        {!!options.length && (
          <>
            <Separator />
            <Label className="flex items-center gap-2 px-2 py-1 [@media(min-height:640px)]:py-2">
              <Thunderbolt aria-hidden /> Reasoning effort
            </Label>
            <Segment
              aria-label="Reasoning effort"
              className={options.length > 4 ? "grid grid-cols-[repeat(auto-fit,minmax(5rem,1fr))]" : "w-full"}
              size={options.length > 4 ? "sm" : "md"}
              selectedKey={current || "auto"}
              onSelectionChange={(key) => setEffort(key === "auto" ? "" : String(key))}
            >
              <Segment.Item id="auto" className="text-foreground">
                Auto
              </Segment.Item>
              {options.map((level) => (
                <Segment.Item key={level} id={level} className="capitalize text-foreground">
                  {level}
                </Segment.Item>
              ))}
            </Segment>
          </>
        )}
        <Button
          size="sm"
          variant="ghost"
          className="justify-start [@media(min-height:640px)]:mt-1"
          onPress={() => {
            setOpen(false);
            configure();
          }}
        >
          <Sliders aria-hidden /> Model roles
        </Button>
      </ModelSelector.Popover>
    </ModelSelector>
  );
}
