import { act, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { createApi, type Fetcher } from "../api";
import type { FactoryLayout, LineShape } from "../types";
import { useFactoryLayout } from "./useFactoryLayout";

interface Sent {
  method: string;
  path: string;
  body?: unknown;
}

const fakeServer = (saved: FactoryLayout | null, refused: string[] = []) => {
  const sent: Sent[] = [];
  const fetcher: Fetcher = (path, init) => {
    const method = init?.method ?? "GET";
    if (method === "GET") {
      return Promise.resolve(saved ? new Response(JSON.stringify(saved)) : new Response("", { status: 404 }));
    }
    sent.push({ method, path, ...(init?.body ? { body: JSON.parse(String(init.body)) } : {}) });
    return Promise.resolve(new Response("", { status: refused.includes(method) ? 500 : 200 }));
  };
  return { api: createApi(fetcher), sent };
};

const noLiveStations = new Set<string>();

const renderLoaded = async (saved: FactoryLayout, refused: string[] = [], liveNames = noLiveStations) => {
  const server = fakeServer(saved, refused);
  const hook = renderHook(({ editing }) => useFactoryLayout("core", server.api, liveNames, editing), {
    initialProps: { editing: true },
  });
  await waitFor(() => expect(hook.result.current.layout).toEqual(saved));
  return { ...hook, ...server };
};

const bent: LineShape = { c: [[100, 200]], a0: { side: "r", t: 0.5 }, a1: { side: "l", t: 0.25 } };

describe("useFactoryLayout resetLine", () => {
  it("Given a saved line shape When resetting the line is refused Then flag the failure and keep the saved shape", async () => {
    // Given
    const saved: FactoryLayout = { pos: { fix: [10, 20] }, lines: { "fix>review": bent } };
    const hook = await renderLoaded(saved, ["DELETE"]);

    // When
    await act(() => hook.result.current.resetLine("fix>review"));

    // Then
    expect(hook.result.current.lineResetFailed).toBe(true);
    expect(hook.result.current.layout?.lines["fix>review"]).toEqual(bent);
  });

  it("Given an unsaved change to a line When resetting the line is refused Then keep its line error", async () => {
    // Given
    const saved: FactoryLayout = { pos: {}, lines: { "fix>review": bent } };
    const hook = await renderLoaded(saved, ["PUT", "DELETE"]);
    const unsaved: LineShape = { c: [[300, 400]] };
    await act(() => hook.result.current.saveLineShape("fix>review", unsaved));

    // When
    await act(() => hook.result.current.resetLine("fix>review"));

    // Then
    expect(hook.result.current.lineError).toEqual({ key: "fix>review", shape: unsaved });
  });

  it("Given no line selected When resetting the line Then send no request and keep the layout", async () => {
    // Given
    const saved: FactoryLayout = { pos: {}, lines: { "fix>review": bent } };
    const hook = await renderLoaded(saved);

    // When
    await act(() => hook.result.current.resetLine(null));

    // Then
    expect(hook.sent).toEqual([]);
    expect(hook.result.current.layout).toEqual(saved);
  });

  it("Given no saved layout When a line is reset Then delete it on the server and the layout stays empty", async () => {
    // Given
    const server = fakeServer(null);
    const hook = renderHook(() => useFactoryLayout("core", server.api, noLiveStations, true));

    // When
    await act(() => hook.result.current.resetLine("fix>review"));

    // Then
    expect(server.sent).toEqual([{ method: "DELETE", path: "/api/factories/core/layout/lines/fix%3Ereview" }]);
    expect(hook.result.current.layout).toBeNull();
    expect(hook.result.current.lineResetFailed).toBe(false);
  });
});

describe("useFactoryLayout resetLineEnd", () => {
  it("Given a line with corners and both ends pinned When resetting its start Then keep the corners and the other end and save them", async () => {
    // Given
    const saved: FactoryLayout = { pos: {}, lines: { "fix>review": bent } };
    const hook = await renderLoaded(saved);

    // When
    act(() => hook.result.current.resetLineEnd("fix>review", "a0"));

    // Then
    const kept: LineShape = { c: [[100, 200]], a1: { side: "l", t: 0.25 } };
    expect(hook.result.current.layout?.lines["fix>review"]).toEqual(kept);
    await waitFor(() =>
      expect(hook.sent).toEqual([{ method: "PUT", path: "/api/factories/core/layout", body: { pos: {}, lines: { "fix>review": kept } } }]),
    );
  });

  it("Given a straight line with both ends pinned When resetting its end Then keep the start pinned and save it", async () => {
    // Given
    const pinned: LineShape = { c: [], a0: { side: "b", t: 0.75 }, a1: { side: "t", t: 0.5 } };
    const hook = await renderLoaded({ pos: {}, lines: { "fix>review": pinned } });

    // When
    act(() => hook.result.current.resetLineEnd("fix>review", "a1"));

    // Then
    const kept: LineShape = { c: [], a0: { side: "b", t: 0.75 } };
    expect(hook.result.current.layout?.lines["fix>review"]).toEqual(kept);
    await waitFor(() =>
      expect(hook.sent).toEqual([{ method: "PUT", path: "/api/factories/core/layout", body: { pos: {}, lines: { "fix>review": kept } } }]),
    );
  });

  it("Given no line selected When resetting a line end Then send no request and keep the layout", async () => {
    // Given
    const saved: FactoryLayout = { pos: {}, lines: { "fix>review": bent } };
    const hook = await renderLoaded(saved);

    // When
    act(() => hook.result.current.resetLineEnd(null, "a0"));

    // Then
    expect(hook.sent).toEqual([]);
    expect(hook.result.current.layout).toEqual(saved);
  });
});

describe("useFactoryLayout draft positions", () => {
  it("Given draft positions for core and minimal When reading draftPositions Then return only core's positions", async () => {
    // Given
    const hook = await renderLoaded({ pos: { review: [0, 0] }, lines: {} });
    act(() => hook.result.current.setDraftPos({ core: { "station-1": [10, 20] }, minimal: { "station-2": [30, 40] } }));

    // When
    const positions = hook.result.current.draftPositions;

    // Then
    expect(positions).toEqual({ "station-1": [10, 20] });
  });

  it("Given a draft position already flushed and dropped When the same station gets a new draft position Then save it again", async () => {
    // Given
    const liveNames = new Set(["fix"]);
    const hook = await renderLoaded({ pos: { review: [0, 0] }, lines: {} }, [], liveNames);
    act(() => hook.result.current.setDraftPos({ core: { fix: [10, 20] } }));
    await waitFor(() => expect(hook.result.current.hasDraftPositions).toBe(false));

    // When
    act(() => hook.result.current.setDraftPos({ core: { fix: [30, 40] } }));

    // Then
    await waitFor(() => expect(hook.result.current.layout?.pos.fix).toEqual([30, 40]));
    await waitFor(() =>
      expect(hook.sent).toEqual([
        { method: "PUT", path: "/api/factories/core/layout", body: { pos: { review: [0, 0], fix: [10, 20] }, lines: {} } },
        { method: "PUT", path: "/api/factories/core/layout", body: { pos: { review: [0, 0], fix: [30, 40] }, lines: {} } },
      ]),
    );
  });
});

const heldPuts = (saved: FactoryLayout) => {
  const answers: ((status: number) => void)[] = [];
  const fetcher: Fetcher = (_path, init) => {
    if ((init?.method ?? "GET") === "GET") return Promise.resolve(new Response(JSON.stringify(saved)));
    return new Promise<Response>((resolve) => answers.push((status) => resolve(new Response("", { status }))));
  };
  return { api: createApi(fetcher), answer: (status: number) => answers.shift()!(status) };
};

const renderHeld = async (saved: FactoryLayout) => {
  const server = heldPuts(saved);
  const hook = renderHook(({ editing }) => useFactoryLayout("core", server.api, noLiveStations, editing), {
    initialProps: { editing: true },
  });
  await waitFor(() => expect(hook.result.current.layout).toEqual(saved));
  return { ...hook, ...server };
};

describe("useFactoryLayout leaving edit mode", () => {
  it("Given a moved station whose position save was refused When edit mode ends Then restore its saved position and clear the error", async () => {
    // Given
    const hook = await renderLoaded({ pos: { plan: [1102, 259] }, lines: {} }, ["PUT"]);
    act(() => hook.result.current.setLayout({ pos: { plan: [1252, 379] }, lines: {} }));
    await act(() => hook.result.current.savePosition("plan", 1252, 379));
    expect(hook.result.current.failedNames).toEqual(["plan"]);

    // When
    hook.rerender({ editing: false });

    // Then
    expect(hook.result.current.layout?.pos.plan).toEqual([1102, 259]);
    expect(hook.result.current.failedNames).toEqual([]);
  });

  it("Given a station with no saved position whose first save was refused When edit mode ends Then drop its position", async () => {
    // Given
    const hook = await renderLoaded({ pos: { review: [0, 0] }, lines: {} }, ["PUT"]);
    act(() => hook.result.current.setLayout({ pos: { review: [0, 0], plan: [50, 60] }, lines: {} }));
    await act(() => hook.result.current.savePosition("plan", 50, 60));

    // When
    hook.rerender({ editing: false });

    // Then
    expect(hook.result.current.layout?.pos).toEqual({ review: [0, 0] });
  });

  it("Given no saved layout and a dragged station whose save was refused When edit mode ends Then the layout counts as not saved", async () => {
    // Given
    const server = fakeServer(null, ["PUT"]);
    const hook = renderHook(({ editing }) => useFactoryLayout("core", server.api, new Set(["fix"]), editing), {
      initialProps: { editing: true },
    });
    act(() => hook.result.current.setDraftPos({ core: { fix: [820, 420] } }));
    await waitFor(() => expect(hook.result.current.failedNames).toEqual(["fix"]));

    // When
    hook.rerender({ editing: false });

    // Then
    expect(hook.result.current.layoutSaved).toBe(false);
  });

  it("Given a position save in flight When edit mode ends and the server then refuses it Then restore the saved position without an error", async () => {
    // Given
    const hook = await renderHeld({ pos: { plan: [1102, 259] }, lines: {} });
    act(() => hook.result.current.setLayout({ pos: { plan: [1252, 379] }, lines: {} }));
    let saving: Promise<void> = Promise.resolve();
    act(() => {
      saving = hook.result.current.savePosition("plan", 1252, 379);
    });

    // When
    hook.rerender({ editing: false });
    await act(async () => {
      hook.answer(500);
      await saving;
    });

    // Then
    expect(hook.result.current.layout?.pos.plan).toEqual([1102, 259]);
    expect(hook.result.current.failedNames).toEqual([]);
  });

  it("Given a retry in flight for a refused save When edit mode ends and the server then accepts it Then the map shows the saved retry position", async () => {
    // Given
    const hook = await renderHeld({ pos: { plan: [1102, 259] }, lines: {} });
    act(() => hook.result.current.setLayout({ pos: { plan: [1252, 379] }, lines: {} }));
    let saving: Promise<void> = Promise.resolve();
    act(() => {
      saving = hook.result.current.savePosition("plan", 1252, 379);
    });
    await act(async () => {
      hook.answer(500);
      await saving;
    });
    act(() => hook.result.current.retryPositions());

    // When
    hook.rerender({ editing: false });
    await act(async () => {
      hook.answer(200);
      await Promise.resolve();
    });

    // Then
    await waitFor(() => expect(hook.result.current.layout?.pos.plan).toEqual([1252, 379]));
    expect(hook.result.current.failedNames).toEqual([]);
  });
});
