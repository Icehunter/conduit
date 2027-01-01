import { Button } from "@heroui/react";
import { useState } from "react";
import { request } from "./api";

export default function LanguageServerTest({ cwd }: { cwd: string }) {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  async function test() {
    setBusy(true);
    setMessage("");
    try {
      const { language } = await request<{ language: string }>("/api/lsp/test", { cwd }, 10000);
      setMessage(`Connected to the ${language} language server. Other languages start on demand.`);
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not start a language server.");
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="mt-2 flex flex-col items-start gap-2">
      <Button size="sm" variant="secondary" isDisabled={!cwd || busy} onPress={test}>
        {busy ? "Connecting…" : "Test language server"}
      </Button>
      <p role="status" className="text-sm text-muted">{message || "Requires a trusted project and an installed language server."}</p>
    </div>
  );
}
