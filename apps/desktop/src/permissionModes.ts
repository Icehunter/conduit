export const permissionModes = [
  { id: "default", label: "Standard", description: "Allow read-only tools and ask before other actions." },
  {
    id: "plan",
    label: "Plan only",
    description: "Explore and plan without changing files. Leave Plan mode to make changes.",
  },
  {
    id: "acceptEdits",
    label: "Accept edits",
    description: "Stage file edits in trusted folders and review the changes at the end of the turn.",
  },
  {
    id: "acceptEditsLive",
    label: "Accept live edits",
    description: "Review staged file changes after each batch of tools, while the turn is running.",
  },
];

export function permissionLabel(id: string) {
  if (id === "bypassPermissions") return "Bypass permissions";
  if (id === "council") return "Council";
  return permissionModes.find((mode) => mode.id === id)?.label ?? id;
}
