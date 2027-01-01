// Desktop payloads from internal/server/onboarding*.go.

export interface SetupGate {
  configured: boolean;
  parseError: string | null;
  onboardingComplete: boolean;
  hasAccounts: boolean;
  hasProviders: boolean;
  hasDefaultModel: boolean;
  displayName: string | null;
  usable: boolean;
}

export interface ProbeResult {
  url: string;
  kind: string;
  ok: boolean;
  models: number;
}

export interface FetchModelsResult {
  models: string[];
  error: string | null;
}

export interface SaveResult {
  ok: boolean;
  error: string | null;
  email: string | null;
  displayName: string | null;
  subscriptionType: string | null;
}

export interface OAuthStarted {
  authUrl: string;
  id: string;
  manualUrl?: string;
  userCode?: string;
}