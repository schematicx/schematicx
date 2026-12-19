import { act, fireEvent, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { createApi } from "../api";
import type { FactoryLayout } from "../types";
import { strictFetch, type Answer, type SentRequest } from "./strictFetch";
import { useFactoryLayout, type FactoryLayoutState } from "./useEditFactoryLayout";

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

function drag(hook: { result: { current: FactoryLayoutState } }, name: string, origin: [number, number], dx: number, dy: number, zoom = 100) {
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

// A server whose GET and PUT answers wait until the test releases them, in the order they were asked.
function heldServer() {
  const sent: SentRequest[] = [];
  const held: { request: SentRequest; release: (answer: Answer) => void }[] = [];
  const hold = (request: SentRequest) =>
    new Promise<Answer>((release) => {
      if (request.method !== "GET") sent.push(request);
      held.push({ request, release });
    });
  const api = createApi(
    strictFetch({
      "GET /api/factories/core/layout": hold,
      "PUT /api/factories/core/layout": hold,
    }),
  );
  return { api, sent, held };
}

describe("useFactoryLayout before the layout is read", () => {
  it("Given the layout GET not answered yet When a card is dragged Then the PUT waits and keeps what the server holds", async () => {
    // Given a server holding a stored line and position, its GET still out
    const server = heldServer();
    const hook = renderHook(() => useFactoryLayout(server.api, "core", true));
    await waitFor(() => expect(server.held).toHaveLength(1));

    // When a card is dragged, then the GET answers
    drag(hook, "fix", [10, 10], 60, 30);
    expect(server.sent).toEqual([]);
    server.held[0]!.release({ status: 200, body: STORED });

    // Then the one PUT holds the stored layout with the new position
    await waitFor(() => expect(server.sent).toHaveLength(1));
    expect(server.sent[0]!.body).toEqual({ pos: { ...STORED.pos, fix: [70, 40] }, lines: STORED.lines });
  });

  it("Given the layout GET failed When a card is dragged Then the layout is read again before the PUT", async () => {
    // Given a server whose first GET fails
    const server = heldServer();
    const hook = renderHook(() => useFactoryLayout(server.api, "core", true));
    await waitFor(() => expect(server.held).toHaveLength(1));
    server.held[0]!.release({ status: 500, body: {} });

    // When a card is dragged, and the second GET answers the stored layout
    drag(hook, "fix", [10, 10], 60, 30);
    await waitFor(() => expect(server.held).toHaveLength(2));
    server.held[1]!.release({ status: 200, body: STORED });

    // Then the PUT keeps what the server holds
    await waitFor(() => expect(server.sent).toHaveLength(1));
    expect(server.sent[0]!.body).toEqual({ pos: { ...STORED.pos, fix: [70, 40] }, lines: STORED.lines });
  });

  it("Given the layout GET fails again When a card is dragged Then no PUT is sent and the card is named as failed", async () => {
    // Given a server whose GETs fail
    const server = heldServer();
    const hook = renderHook(() => useFactoryLayout(server.api, "core", true));
    await waitFor(() => expect(server.held).toHaveLength(1));
    server.held[0]!.release({ status: 500, body: {} });

    // When a card is dragged and the second GET fails too
    drag(hook, "fix", [10, 10], 60, 30);
    await waitFor(() => expect(server.held).toHaveLength(2));
    server.held[1]!.release({ status: 500, body: {} });

    // Then
    await waitFor(() => expect(hook.result.current.failedNames).toEqual(["fix"]));
    expect(server.sent).toEqual([]);
  });
});

describe("useFactoryLayout overlapping saves", () => {
  it("Given a card moved twice When the first PUT is taken and the second refused Then it is drawn at the first move", async () => {
    // Given a read layout and a card moved once, its PUT still out
    const server = heldServer();
    const hook = renderHook(() => useFactoryLayout(server.api, "core", true));
    await waitFor(() => expect(server.held).toHaveLength(1));
    server.held[0]!.release({ status: 200, body: STORED });
    await waitFor(() => expect(hook.result.current.layout).toEqual(STORED));
    drag(hook, "plan", [1102, 259], 60, 0);
    await waitFor(() => expect(server.sent).toHaveLength(1));

    // When it is moved again before the answer, the first PUT is taken and the second refused
    drag(hook, "plan", [1162, 259], 60, 0);
    expect(server.sent).toHaveLength(1);
    server.held[1]!.release({ status: 200, body: {} });
    await waitFor(() => expect(server.sent).toHaveLength(2));
    server.held[2]!.release({ status: 500, body: {} });

    // Then the card is back at the first move, the one the server took
    await waitFor(() => expect(hook.result.current.failedNames).toEqual(["plan"]));
    expect(hook.result.current.layout?.pos.plan).toEqual([1162, 259]);
  });
});

describe("useFactoryLayout a reset between moves", () => {
  it("Given the GET held while Review moves, the layout is reset and Build moves When all is taken Then only Build is stored", async () => {
    // Given a server whose GET, PUTs and DELETE wait, with Review moved, Reset layout clicked and Build moved
    const sent: SentRequest[] = [];
    const held: ((answer: Answer) => void)[] = [];
    const hold = (request: SentRequest) =>
      new Promise<Answer>((release) => {
        if (request.method !== "GET") sent.push(request);
        held.push(release);
      });
    const api = createApi(
      strictFetch({
        "GET /api/factories/core/layout": hold,
        "PUT /api/factories/core/layout": hold,
        "DELETE /api/factories/core/layout": hold,
      }),
    );
    const hook = renderHook(() => useFactoryLayout(api, "core", true));
    await waitFor(() => expect(held).toHaveLength(1));
    drag(hook, "review", [40, 220], 60, 0);
    void hook.result.current.resetLayout();
    drag(hook, "build", [280, 60], 0, 60);

    // When the GET answers and every write is taken in turn
    held[0]!({ status: 200, body: { pos: {}, lines: {} } });
    for (let i = 1; i <= 3; i++) {
      await waitFor(() => expect(held).toHaveLength(i + 1));
      held[i]!({ status: sent[i - 1]!.method === "DELETE" ? 204 : 200, body: {} });
    }

    // Then the writes are PUT Review, DELETE, PUT Build, and only Build is drawn moved
    expect(sent.map((r) => [r.method, r.body])).toEqual([
      ["PUT", { pos: { review: [100, 220] }, lines: {} }],
      ["DELETE", undefined],
      ["PUT", { pos: { build: [280, 120] }, lines: {} }],
    ]);
    await waitFor(() => expect(hook.result.current.layout).toEqual({ pos: { build: [280, 120] }, lines: {} }));
  });
});
