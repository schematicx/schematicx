import { describe, expect, it, vi } from "vitest";
import { retryItem } from "./retry";

describe("retryItem", () => {
  it("Given an item When retrying Then POST to the item's retry endpoint", async () => {
    // Given
    const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ station: "build" }), { status: 202 }));

    // When
    const result = await retryItem("a b", fetcher);

    // Then
    expect(result).toEqual({ ok: true });
    expect(fetcher).toHaveBeenCalledWith("/api/work-items/a%20b/retry", { method: "POST" });
  });

  it("Given the server refuses with a reason When retrying Then pass the reason on", async () => {
    // Given
    const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: "all 3 working slots are in use" }), { status: 409 }));

    // When
    const result = await retryItem("a", fetcher);

    // Then
    expect(result).toEqual({ ok: false, message: "all 3 working slots are in use" });
  });

  it("Given a refusal without a readable body When retrying Then give a plain message", async () => {
    // When
    const result = await retryItem("a", vi.fn().mockResolvedValue(new Response("<html>", { status: 409 })));

    // Then
    expect(result).toEqual({ ok: false, message: "Retry didn't start. Try again." });
  });

  it("Given a 503 with a reason When retrying Then pass the reason on", async () => {
    // Given
    const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: "a run is active" }), { status: 503 }));

    // When
    const result = await retryItem("a", fetcher);

    // Then
    expect(result).toEqual({ ok: false, message: "a run is active" });
  });

  it.each([
    ["a number", { error: 42 }],
    ["null", { error: null }],
    ["an empty string", { error: "" }],
    ["missing", {}],
  ])("Given a 409 whose error is %s When retrying Then give a plain message", async (_name, body) => {
    // Given
    const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status: 409 }));

    // When
    const result = await retryItem("a", fetcher);

    // Then
    expect(result).toEqual({ ok: false, message: "Retry didn't start. Try again." });
  });

  it.each([500, 404])("Given a %i with a reason in the body When retrying Then give a plain message", async (status) => {
    // Given
    const response = new Response(JSON.stringify({ error: "internal detail" }), { status });
    const readBody = vi.spyOn(response, "json");

    // When
    const result = await retryItem("a", vi.fn().mockResolvedValue(response));

    // Then
    expect(result).toEqual({ ok: false, message: "Retry didn't start. Try again." });
    expect(readBody).not.toHaveBeenCalled();
  });

  it("Given an id with special characters When retrying Then encode it in the path", async () => {
    // Given
    const fetcher = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));

    // When
    await retryItem("a/b?c#d", fetcher);

    // Then
    expect(fetcher).toHaveBeenCalledWith("/api/work-items/a%2Fb%3Fc%23d/retry", { method: "POST" });
  });

  it("Given a lost connection When retrying Then give a plain message", async () => {
    // When
    const result = await retryItem("a", vi.fn().mockRejectedValue(new TypeError("offline")));

    // Then
    expect(result).toEqual({ ok: false, message: "Retry didn't start. Try again." });
  });
});
