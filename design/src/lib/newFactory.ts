import { unconvertibleCharacters } from "./factories";

export type TemplateName = "core" | "minimal";

/** The station chains of the two templates the definition folder offers, the end station last. */
export const TEMPLATES: Record<TemplateName, string[]> = {
  core: ["triage", "spec", "spec review", "plan", "build", "review", "fix", "merge", "done"],
  minimal: ["triage", "build", "review", "merge", "done"],
};

export const TEMPLATE_NAMES: TemplateName[] = ["core", "minimal"];

/** What `POST /api/factories` answers when it opened the pull request. */
export interface CreatedFactory {
  key: string;
  letter: string;
  color: string;
  pullRequest: number;
  url: string;
}

/** `message` is the engine's refusal text when the response body carried one. */
export type CreateResult = { ok: true; created: CreatedFactory } | { ok: false; message?: string };

/** Keys the engine reserves because they clash with a station label (`NewFactoryPullRequests.kt`). */
export const RESERVED_KEYS = ["triage", "spec", "spec-review", "plan", "build", "review", "fix", "merge", "done", "ready", "committed"];

export type RefusalKind = "invalid" | "reserved" | "exists" | "open-pr" | "refused";

export interface Refusal {
  kind: RefusalKind;
  message: string;
}

/** The refusals the page can know before calling, in the engine's order; null when the name may be sent. */
export function checkName(name: string, key: string, existing: string[]): Refusal | null {
  const unconvertible = unconvertibleCharacters(name);
  if (unconvertible.length > 0) {
    return {
      kind: "invalid",
      message: `the name '${name}' has characters the key cannot hold: ${unconvertible.join(" ")}; use letters a-z and digits`,
    };
  }
  if (key === "") {
    const message = name.trim() === "" ? "the name is empty: give the factory a name" : `the name '${name}' is not a valid key: it needs at least one letter or digit`;
    return { kind: "invalid", message };
  }
  if (RESERVED_KEYS.includes(key)) return { kind: "reserved", message: `the key '${key}' is reserved: it clashes with a factory:${key} label` };
  if (existing.includes(key)) return { kind: "exists", message: `the key '${key}' is taken: the definition already has a factories/${key} folder` };
  return null;
}

/** Sorts an engine refusal message into the slot's kind. */
export function engineRefusal(message: string): Refusal {
  return { kind: message.includes("open new-factory pull request") ? "open-pr" : "refused", message };
}

export async function createFactory(template: TemplateName, name: string, fetcher: typeof fetch = fetch): Promise<CreateResult> {
  try {
    const response = await fetcher("/api/factories", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ template, name }),
    });
    if (!response.ok) {
      const refused = (await response.json().catch(() => null)) as { message?: unknown } | null;
      return typeof refused?.message === "string" && refused.message !== "" ? { ok: false, message: refused.message } : { ok: false };
    }
    const body = (await response.json()) as Partial<CreatedFactory>;
    if (typeof body.key !== "string" || typeof body.url !== "string" || typeof body.pullRequest !== "number") return { ok: false };
    return { ok: true, created: body as CreatedFactory };
  } catch {
    return { ok: false };
  }
}

/** `owner/repo#12` for a GitHub pull request link, else `#12`. */
export function pullRequestLabel(url: string, number: number): string {
  const match = /github\.com\/([^/]+\/[^/]+)\/pull\/\d+/.exec(url);
  return match ? `${match[1]}#${number}` : `#${number}`;
}
