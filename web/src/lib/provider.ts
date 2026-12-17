import type { Provider } from "../types";

/** The line a run's chat opens with: "Codex · <model>", or "Codex" without a model; a claude run has none. */
export function providerLine(run: { provider: Provider; model?: string }): string | undefined {
  if (run.provider !== "codex") return undefined;
  return run.model ? `Codex · ${run.model}` : "Codex";
}

/** The name a badge shows for an agent's provider: "Codex" for codex, none for claude, the default. */
export function providerBadge(provider: Provider | undefined): string | undefined {
  return provider === "codex" ? "Codex" : undefined;
}
