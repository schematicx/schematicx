import { act, fireEvent, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { createApi } from "../api";
import type { FactoryLayout } from "../types";
import { strictFetch, type Answer, type SentRequest } from "./strictFetch";
import { useFactoryLayout } from "./useFactoryLayout";

const STORED: FactoryLayout = { pos: { plan: [1102, 259] }, lines: { "plan>build": { c: [[300, 400]] } } };

// A server holding `stored` that answers each PUT with the next of `puts`, and records what it was sent.
function server(stored: FactoryLayout | null, puts: number[] = [200]) {
  const sent: SentRequest[] = [];
  let put = 0;
  const api = createApi(
    strictFetch({
      "GET /api/factories/core/layout": { status: 200, body: stored ?? { pos: {}, lines: {} } },
      "PUT /api/factories/core/layout": (request): Answer => {
        sent.push(request);
        return { status: puts[Math.min(put++, puts.length - 1)]!, body: request.body };
      },
      "DELETE /api/factories/core/layout": (request): Answer => {
        sent.push(request);
        return { status: 204 };
      },
    }),
  );
  return { api, sent };
}

async function renderLoaded(stored: FactoryLayout, puts?: number[]) {
  const { api, sent } = server(stored, puts);
  const hook = renderHook(({ editing }) => useFactoryLayout(api, "core", editing), { initialProps: { editing: true } });
  await waitFor(() => expect(hook.result.current.layout).toEqual(stored));
  return { ...hook, sent };
}

function drag(hook: Awaited<ReturnType<typeof renderLoaded>>, name: string, origin: [number, number], dx: number, dy: number, zoom = 100) {
  act(() => hook.result.current.pressCard(name, origin, { button: 0, clientX: 100, clientY: 100 }, zoom));
  fireEvent.pointerMove(window, { clientX: 100 + dx, clientY: 100 + dy });
  fireEvent.pointerUp(window, { clientX: 100 + dx, clientY: 100 + dy });
}

describe("useFactoryLayout dragging", () => {
  it("Given a stored layout When a card is dragged in edit mode Then one PUT sends the whole layout with its new position", async () => {
    // Given
    const hook = await renderLoaded(STORED);

    // When
    drag(hook, "plan", [1102, 259], 60, 30);

    // Then
    await waitFor(() => expect(hook.sent).toHaveLength(1));
    expect(hook.sent[0]!.body).toEqual({ pos: { plan: [1162, 289] }, lines: STORED.lines });
  });

  it("Given the map at 50% When a card is dragged 60px Then it moves 120 map pixels", async () => {
    // Given
    const hook = await renderLoaded(STORED);

    // When
    drag(hook, "plan", [1102, 259], 60, 0, 50);

    // Then
    await waitFor(() => expect(hook.result.current.layout?.pos.plan).toEqual([1222, 259]));
  });

  it("Given edit mode When a press moves under 3px Then no PUT is sent", async () => {
    // Given
    const hook = await renderLoaded(STORED);

    // When
    drag(hook, "plan", [1102, 259], 2, 0);

    // Then
    expect(hook.result.current.clickEndsDrag()).toBe(false);
    expect(hook.sent).toEqual([]);
  });

  it("Given the map out of edit mode When a card is dragged Then it stays and no PUT is sent", async () => {
    // Given
    const hook = await renderLoaded(STORED);
    hook.rerender({ editing: false });

    // When
    drag(hook, "plan", [1102, 259], 60, 30);

    // Then
    expect(hook.result.current.layout).toEqual(STORED);
    expect(hook.sent).toEqual([]);
  });
});

describe("useFactoryLayout refused saves", () => {
  it("Given the server refuses the PUT When a card is dragged Then it is drawn at its stored position and named as failed", async () => {
    // Given
    const hook = await renderLoaded(STORED, [500]);

    // When
    drag(hook, "plan", [1102, 259], 60, 30);

    // Then
    await waitFor(() => expect(hook.result.current.failedNames).toEqual(["plan"]));
    expect(hook.result.current.layout?.pos.plan).toEqual([1102, 259]);
  });

  it("Given a refused save When Retry is accepted Then the same PUT is sent again and the card is at its new position", async () => {
    // Given
    const hook = await renderLoaded(STORED, [500, 200]);
    drag(hook, "plan", [1102, 259], 60, 30);
    await waitFor(() => expect(hook.result.current.failedNames).toEqual(["plan"]));

    // When
    act(() => hook.result.current.retry());

    // Then
    await waitFor(() => expect(hook.result.current.failedNames).toEqual([]));
    expect(hook.sent.map((r) => r.body)).toEqual([hook.sent[0]!.body, hook.sent[0]!.body]);
    expect(hook.result.current.layout?.pos.plan).toEqual([1162, 289]);
  });

  it("Given a refused save When edit mode ends Then the failure is forgotten and the card stays at its stored position", async () => {
    // Given
    const hook = await renderLoaded(STORED, [500]);
    drag(hook, "plan", [1102, 259], 60, 30);
    await waitFor(() => expect(hook.result.current.failedNames).toEqual(["plan"]));

    // When
    hook.rerender({ editing: false });

    // Then
    expect(hook.result.current.failedNames).toEqual([]);
    expect(hook.result.current.layout?.pos.plan).toEqual([1102, 259]);
  });
});

describe("useFactoryLayout mid-drag", () => {
  it("Given a card dragged and still held When edit mode ends Then one PUT saves where it was and later moves are ignored", async () => {
    // Given
    const hook = await renderLoaded(STORED);
    act(() => hook.result.current.pressCard("plan", [1102, 259], { button: 0, clientX: 100, clientY: 100 }, 100));
    fireEvent.pointerMove(window, { clientX: 100, clientY: 280 });

    // When
    hook.rerender({ editing: false });
    fireEvent.pointerMove(window, { clientX: 400, clientY: 400 });
    fireEvent.pointerUp(window, { clientX: 400, clientY: 400 });

    // Then
    await waitFor(() => expect(hook.sent).toHaveLength(1));
    expect(hook.sent[0]!.body).toEqual({ pos: { plan: [1102, 439] }, lines: STORED.lines });
    await waitFor(() => expect(hook.result.current.layout?.pos.plan).toEqual([1102, 439]));
  });
});

describe("useFactoryLayout resetLayout", () => {
  it("Given a stored layout When the layout is reset Then a DELETE is sent and there is no layout to draw", async () => {
    // Given
    const hook = await renderLoaded(STORED);

    // When
    await act(() => hook.result.current.resetLayout());

    // Then
    expect(hook.sent.map((r) => r.method)).toEqual(["DELETE"]);
    expect(hook.result.current.layout).toBeNull();
  });

  it("Given a refused save When the layout is reset Then the failure is gone", async () => {
    // Given
    const hook = await renderLoaded(STORED, [500]);
    drag(hook, "plan", [1102, 259], 60, 30);
    await waitFor(() => expect(hook.result.current.failedNames).toEqual(["plan"]));

    // When
    await act(() => hook.result.current.resetLayout());

    // Then
    expect(hook.result.current.failedNames).toEqual([]);
  });
});
