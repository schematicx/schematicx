export type RetryResult = { ok: true } | { ok: false; message: string };

const FALLBACK = "Retry didn't start. Try again.";

async function reasonOf(response: Response): Promise<string> {
  try {
    const body: unknown = await response.json();
    const error = typeof body === "object" && body !== null && "error" in body ? body.error : undefined;
    return typeof error === "string" && error !== "" ? error : FALLBACK;
  } catch {
    return FALLBACK;
  }
}

// The server answers 409 with its reason when the item has not failed, a run is active or every slot is busy.
export async function retryItem(itemId: string, fetcher: (path: string, init?: RequestInit) => Promise<Response> = fetch): Promise<RetryResult> {
  try {
    const response = await fetcher(`/api/work-items/${encodeURIComponent(itemId)}/retry`, { method: "POST" });
    if (response.ok) return { ok: true };
    return { ok: false, message: response.status === 409 || response.status === 503 ? await reasonOf(response) : FALLBACK };
  } catch {
    return { ok: false, message: FALLBACK };
  }
}
