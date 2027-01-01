import { useEffect, useLayoutEffect, useState } from "react";
import { Alert, Button, Spinner } from "@heroui/react";
import { isTauri } from "@tauri-apps/api/core";
import { Moon, Sun } from "@gravity-ui/icons";
import "@fontsource-variable/inter";
import "./App.css";
import MainScreen from "./MainScreen";
import Onboarding from "./Onboarding";
import type { SetupGate } from "./types";
import { request } from "./api";

export default function App() {
  const [dark, setDark] = useState(() => localStorage.getItem("theme") !== "light");
  const [gate, setGate] = useState<SetupGate>();
  const [error, setError] = useState("");
  const [size, setSize] = useState(() => localStorage.getItem("textScale") || "100");
  useLayoutEffect(() => {
    // Glass inherits foreground and surface tokens from HeroUI's base mode.
    const root = document.documentElement;
    const mode = dark ? "dark" : "light";
    root.classList.toggle("dark", dark);
    root.classList.toggle("light", !dark);
    root.dataset.theme = `glass-${mode}`;
    root.style.fontSize = size + "%";
    localStorage.setItem("theme", mode);
    localStorage.setItem("textScale", size);
  }, [dark, size]);
  function refresh() {
    setError("");
    if (!isTauri()) {
      setError("Launch Conduit Code with pnpm tauri dev to connect to the desktop service.");
      return;
    }
    request<SetupGate>("/api/onboarding/gate")
      .then(setGate)
      .catch((e) => setError(String(e)));
  }
  useEffect(refresh, []);
  const toggleTheme = () => setDark((v) => !v);
  return (
    <main className="h-dvh overflow-hidden">
      {gate?.usable ? (
        <MainScreen {...{ gate, dark, toggleTheme, size, setSize }} onRefresh={refresh} />
      ) : (
        <div className="flex h-dvh items-center-safe justify-center overflow-auto p-5">
          <Button
            isIconOnly
            variant="ghost"
            className="absolute right-3 top-3"
            onPress={toggleTheme}
            aria-label={dark ? "Use light theme" : "Use dark theme"}
          >
            {dark ? <Sun /> : <Moon />}
          </Button>
          {error ? (
            <Alert status="danger" className="max-w-md">
              <Alert.Content>
                <Alert.Title>Could not load Conduit</Alert.Title>
                <Alert.Description>{error}</Alert.Description>
              </Alert.Content>
              <Button variant="secondary" onPress={refresh}>
                Retry
              </Button>
            </Alert>
          ) : gate ? (
            <Onboarding parseError={gate.parseError} onFinished={refresh} />
          ) : (
            <Spinner aria-label="Connecting to Conduit" />
          )}
        </div>
      )}
    </main>
  );
}
