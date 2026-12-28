import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi, type Mock } from "vitest";
import type { Fetcher } from "../api";
import { stationFiles } from "../fixtures/oldDefinitions";
import { FactoryOverviewPage } from "./FactoryOverviewPage";
import { apiOf, setupOverview, station, worldSnapshot } from "./FactoryOverviewPage.testkit";

type SentLine = { c: unknown; a0: { side: unknown; t: number }; a1: unknown };
const sentBody = (init?: RequestInit): unknown => {
  if (typeof init?.body !== "string") throw new Error("the request has no JSON body");
  return JSON.parse(init.body);
};
const sentLineOf = (init?: RequestInit): SentLine => {
  const line = sentBody(init);
  if (typeof line !== "object" || line === null || !("c" in line) || !("a1" in line) || !("a0" in line)) throw new Error("the request is not a line");
  const { a0 } = line;
  if (typeof a0 !== "object" || a0 === null || !("side" in a0) || !("t" in a0) || typeof a0.t !== "number") throw new Error("the line has no a0 end");
  return { c: line.c, a0: { side: a0.side, t: a0.t }, a1: line.a1 };
};

setupOverview();

describe("Factory overview line dragging", () => {
  const json = (body: unknown, status = 200) => Promise.resolve(new Response(JSON.stringify(body), { status }));
  const puts = (fetcher: Mock<Fetcher>) =>
    fetcher.mock.calls.filter(([, init]) => init?.method === "PUT");
  const fetcherWith = (putStatuses: number[], layout: unknown = { pos: {}, lines: {} }) => {
    let call = 0;
    return vi.fn<Fetcher>((url: string, init?: RequestInit) => {
      if (init?.method === "PUT") return json({}, putStatuses[Math.min(call++, putStatuses.length - 1)]);
      return url.endsWith("/layout") ? json(layout) : json(stationFiles("core")!);
    });
  };
  const fetcher200 = () => fetcherWith([200]);
  const mountSelected = async (fetcher: Fetcher) => {
    render(<FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey="core" factoryName="Core" api={apiOf(fetcher)} />);
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-add").disabled).toBe(false));
    fireEvent.click(screen.getByTestId("fe-line-merge-build"));
  };
  const handle = (id: string) => screen.getByTestId(`fe-line-handle-${id}`);
  const edgeD = () => document.querySelector("svg.edges path[data-edge='merge>build']")!.getAttribute("d");
  const resetLine = () => screen.getByTestId<HTMLButtonElement>("fe-reset-line");
  const sentLine = (fetcher: Mock<Fetcher>) => sentLineOf(puts(fetcher)[0]![1]);
  const drag = (id: string, dx: number, dy: number) => {
    fireEvent.mouseDown(handle(id), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.mouseMove(window, { clientX: 100 + dx, clientY: 100 + dy });
    fireEvent.mouseUp(window, { clientX: 100 + dx, clientY: 100 + dy });
  };
  const AUTOMATIC = "M355,282 L355,304 L780,304 L780,282";

  afterEach(() => {
    window.location.hash = "";
  });

  it("Given an automatic line selected When its middle segment is dragged down Then the line moves and one PUT carries its shape", async () => {
    // Given
    const fetcher = fetcherWith([200]);
    await mountSelected(fetcher);
    expect(edgeD()).toBe(AUTOMATIC);

    // When
    drag("seg-1", 5, 30);

    // Then
    expect(edgeD()).toBe("M355,282 L355,334 L780,334 L780,282");
    await waitFor(() => expect(puts(fetcher)).toHaveLength(1));
    expect(puts(fetcher)[0]![0]).toBe("/api/factories/core/layout/lines/merge%3Ebuild");
    expect(sentLine(fetcher)).toEqual({ c: [[355, 334], [780, 334]], a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.133 } });
  });

  it("Given a line segment drag in progress When Done editing is clicked and the mouse moves again Then the line stays put", async () => {
    // Given
    await mountSelected(fetcherWith([200]));
    fireEvent.mouseDown(handle("seg-1"), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.mouseMove(window, { clientX: 105, clientY: 130 });
    fireEvent.click(screen.getByTestId("fe-done"));
    const shown = edgeD();

    // When
    fireEvent.mouseMove(window, { clientX: 105, clientY: 300 });

    // Then
    expect(edgeD()).toBe(shown);
  });

  it("Given a selected line lowered so its first segment has a handle When that segment is dragged sideways Then its start slides along the station's side", async () => {
    // Given
    const fetcher = fetcherWith([200]);
    await mountSelected(fetcher);
    drag("seg-1", 0, 40);
    await waitFor(() => expect(puts(fetcher)).toHaveLength(1));

    // When
    drag("seg-0", 15, 40);

    // Then
    await waitFor(() => expect(puts(fetcher)).toHaveLength(2));
    const sent = sentLineOf(puts(fetcher)[1]![1]);
    expect(sent.c).toEqual([[370, 344], [780, 344]]);
    expect(sent.a0.side).toBe("b");
    expect(sent.a0.t).toBeCloseTo(0.6, 6);
  });

  it("Given a selected line When a segment moves under 3px Then nothing is sent", async () => {
    // Given
    const fetcher = fetcherWith([200]);
    await mountSelected(fetcher);

    // When
    drag("seg-1", 0, 2);

    // Then
    expect(edgeD()).toBe(AUTOMATIC);
    expect(puts(fetcher)).toHaveLength(0);
  });

  it("Given a selected line When its last end is dragged to the bottom side Then the PUT puts that end in the middle of the bottom", async () => {
    // Given
    const fetcher = fetcherWith([200]);
    await mountSelected(fetcher);

    // When
    drag("a1", 55, 10);

    // Then
    await waitFor(() => expect(puts(fetcher)).toHaveLength(1));
    expect(sentLine(fetcher).a1).toEqual({ side: "b", t: 0.5 });
  });

  it("Given a selected line When no end is being dragged Then the four side dots are not shown", async () => {
    // Given
    await mountSelected(fetcher200());

    // When
    const dots = document.querySelectorAll("[data-testid^='fe-side-dot-']");

    // Then
    expect(dots).toHaveLength(0);
  });

  it("Given an end being dragged When the pointer has moved Then the four side middles of its station show", async () => {
    // Given
    await mountSelected(fetcher200());
    fireEvent.mouseDown(handle("a1"), { button: 0, clientX: 100, clientY: 100 });

    // When
    fireEvent.mouseMove(window, { clientX: 80, clientY: 100 });

    // Then
    const at = (side: string) => {
      const dot = screen.getByTestId(`fe-side-dot-${side}`);
      return [dot.style.left, dot.style.top];
    };
    expect(document.querySelectorAll("[data-testid^='fe-side-dot-']")).toHaveLength(4);
    expect(at("l")).toEqual(["760px", "251px"]);
    expect(at("r")).toEqual(["910px", "251px"]);
    expect(at("t")).toEqual(["835px", "220px"]);
    expect(at("b")).toEqual(["835px", "282px"]);
  });

  it("Given the start end being dragged When the pointer has moved Then the four side middles of the source station show", async () => {
    // Given
    await mountSelected(fetcher200());
    fireEvent.mouseDown(handle("a0"), { button: 0, clientX: 100, clientY: 100 });

    // When
    fireEvent.mouseMove(window, { clientX: 120, clientY: 100 });

    // Then
    const merge = station("merge");
    const left = parseFloat(merge.style.left);
    const top = parseFloat(merge.style.top);
    const at = (side: string) => {
      const dot = screen.getByTestId(`fe-side-dot-${side}`);
      return [parseFloat(dot.style.left), parseFloat(dot.style.top)];
    };
    expect(document.querySelectorAll("[data-testid^='fe-side-dot-']")).toHaveLength(4);
    expect(at("l")).toEqual([left, top + 31]);
    expect(at("r")).toEqual([left + 150, top + 31]);
    expect(at("t")).toEqual([left + 75, top]);
    expect(at("b")).toEqual([left + 75, top + 62]);
  });

  it("Given a selected line When a segment is dragged with the right button Then the line stays put and nothing is sent", async () => {
    // Given
    const fetcher = fetcherWith([200]);
    await mountSelected(fetcher);

    // When
    fireEvent.mouseDown(handle("seg-1"), { button: 2, clientX: 100, clientY: 100 });
    fireEvent.mouseMove(window, { clientX: 100, clientY: 140 });
    fireEvent.mouseUp(window, { clientX: 100, clientY: 140 });

    // Then
    expect(edgeD()).toBe(AUTOMATIC);
    expect(puts(fetcher)).toHaveLength(0);
  });

  it("Given an end that was dragged When the pointer is released Then the side dots are gone", async () => {
    // Given
    await mountSelected(fetcher200());
    fireEvent.mouseDown(handle("a1"), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.mouseMove(window, { clientX: 80, clientY: 100 });

    // When
    fireEvent.mouseUp(window, { clientX: 80, clientY: 100 });

    // Then
    expect(document.querySelectorAll("[data-testid^='fe-side-dot-']")).toHaveLength(0);
  });

  it("Given a segment being dragged When the pointer has moved Then no side dots show", async () => {
    // Given
    await mountSelected(fetcher200());
    fireEvent.mouseDown(handle("seg-1"), { button: 0, clientX: 100, clientY: 100 });

    // When
    fireEvent.mouseMove(window, { clientX: 100, clientY: 130 });

    // Then
    expect(document.querySelectorAll("[data-testid^='fe-side-dot-']")).toHaveLength(0);
  });

  it("Given a line with no saved shape When a segment is dragged and saved Then Reset line is enabled", async () => {
    // Given
    await mountSelected(fetcher200());
    expect(resetLine().disabled).toBe(true);

    // When
    drag("seg-1", 0, 30);

    // Then
    await waitFor(() => expect(resetLine().disabled).toBe(false));
  });

  it("Given a server that rejects the PUT When a segment is dragged Then an error shows and Reset line stays disabled", async () => {
    // Given
    const fetcher = fetcherWith([500]);
    await mountSelected(fetcher);

    // When
    drag("seg-1", 0, 30);

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-line-error").textContent).toContain("merge to build"));
    expect(resetLine().disabled).toBe(true);
  });

  it("Given a rejected PUT When Retry is clicked and the server accepts Then the same shape is sent again and the error goes", async () => {
    // Given
    const fetcher = fetcherWith([500, 200]);
    await mountSelected(fetcher);
    drag("seg-1", 0, 30);
    await waitFor(() => expect(screen.getByTestId("fe-line-retry")).toBeTruthy());

    // When
    fireEvent.click(screen.getByTestId("fe-line-retry"));

    // Then
    await waitFor(() => expect(screen.queryByTestId("fe-line-error")).toBeNull());
    expect(puts(fetcher)).toHaveLength(2);
    expect(puts(fetcher)[1]![1]).toEqual(puts(fetcher)[0]![1]);
    expect(resetLine().disabled).toBe(false);
  });

  it("Given a saved shape for the line When the page loads Then the line is drawn from it and Reset line is enabled", async () => {
    // Given
    const saved = { pos: {}, lines: { "merge>build": { c: [[355, 500], [950, 500], [950, 251]], a0: { side: "b", t: 0.5 }, a1: { side: "r", t: 0.5 } } } };

    // When
    await mountSelected(fetcherWith([200], saved));

    // Then
    await waitFor(() => expect(edgeD()).toBe("M355,282 L355,500 L950,500 L950,251 L910,251"));
    expect(resetLine().disabled).toBe(false);
  });

  it("Given the normal map When it is read Then no line handles are drawn", () => {
    // Given
    render(<FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey="core" factoryName="Core" api={apiOf(fetcher200())} />);

    // When
    const handles = document.querySelectorAll("[data-testid^='fe-line-handle-']");

    // Then
    expect(handles).toHaveLength(0);
  });
});

describe("Factory overview line resetting", () => {
  const json = (body: unknown, status = 200) => Promise.resolve(new Response(JSON.stringify(body), { status }));
  const SHAPED = { c: [[355, 500], [950, 500], [950, 251]], a0: { side: "b", t: 0.5 }, a1: { side: "r", t: 0.5 } };
  const AUTOMATIC = "M355,282 L355,304 L780,304 L780,282";
  const SHAPED_D = "M355,282 L355,500 L950,500 L950,251 L910,251";
  const calls = (fetcher: Mock<Fetcher>, method: string) =>
    fetcher.mock.calls.filter(([, init]) => init?.method === method);
  const server = (
    lines: Record<string, unknown>,
    deleteStatus = 200,
    { pos = {}, putStatuses = [200] }: { pos?: Record<string, [number, number]>; putStatuses?: number[] } = {},
  ) => {
    const stored = { ...lines };
    let put = 0;
    const fetcher = vi.fn<Fetcher>((url: string, init?: RequestInit) => {
      const edge = url.includes("/layout/lines/") ? decodeURIComponent(url.split("/layout/lines/")[1]!) : null;
      if (init?.method === "PUT" && edge) {
        const status = putStatuses[Math.min(put++, putStatuses.length - 1)]!;
        if (status === 200) stored[edge] = sentBody(init);
        return json({}, status);
      }
      if (init?.method === "DELETE" && edge) {
        if (deleteStatus === 200) delete stored[edge];
        return json({}, deleteStatus);
      }
      return url.endsWith("/layout") ? json({ pos, lines: stored }) : json(stationFiles("core")!);
    });
    return fetcher;
  };
  const mountSelected = async (fetcher: Fetcher) => {
    render(<FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey="core" factoryName="Core" api={apiOf(fetcher)} />);
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-add").disabled).toBe(false));
    fireEvent.click(screen.getByTestId("fe-line-merge-build"));
  };
  const handle = (id: string) => screen.getByTestId(`fe-line-handle-${id}`);
  const edgeD = () => document.querySelector("svg.edges path[data-edge='merge>build']")!.getAttribute("d");
  const resetLine = () => screen.getByTestId<HTMLButtonElement>("fe-reset-line");
  const sent = (fetcher: Mock<Fetcher>) => sentLineOf(calls(fetcher, "PUT")[0]![1]);
  const BUILD_REVIEW = { c: [[835, 520], [595, 520]], a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.5 } };
  const BUILD_REVIEW_D = "M835,282 L835,520 L595,520 L595,282";
  const buildReviewD = () => document.querySelector("svg.edges path[data-edge='build>review']")!.getAttribute("d");
  const dragSegment = (id: string, dy: number) => {
    fireEvent.mouseDown(handle(id), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.mouseMove(window, { clientX: 100, clientY: 100 + dy });
    fireEvent.mouseUp(window, { clientX: 100, clientY: 100 + dy });
  };

  afterEach(() => {
    window.location.hash = "";
  });

  it("Given a line shaped at both ends When one end handle is double-clicked Then a PUT keeps the other end and the bends and sends the automatic start", async () => {
    // Given
    const fetcher = server({ "merge>build": SHAPED });
    await mountSelected(fetcher);
    await waitFor(() => expect(edgeD()).toBe(SHAPED_D));

    // When
    fireEvent.doubleClick(handle("a0"));

    // Then
    await waitFor(() => expect(calls(fetcher, "PUT")).toHaveLength(1));
    expect(calls(fetcher, "PUT")[0]![0]).toBe("/api/factories/core/layout/lines/merge%3Ebuild");
    // The automatic start of merge for a first bend at (355,500) is its bottom side at 0.5.
    expect(sent(fetcher)).toEqual({ c: SHAPED.c, a0: { side: "b", t: 0.5 }, a1: SHAPED.a1 });
    expect(calls(fetcher, "DELETE")).toHaveLength(0);
    expect(resetLine().disabled).toBe(false);
  });

  it("Given a line with only its start shaped When that end is double-clicked Then a DELETE is sent and the line is automatic", async () => {
    // Given
    const fetcher = server({ "merge>build": { c: [], a0: SHAPED.a0 } });
    await mountSelected(fetcher);
    await waitFor(() => expect(resetLine().disabled).toBe(false));

    // When
    fireEvent.doubleClick(handle("a0"));

    // Then
    await waitFor(() => expect(calls(fetcher, "DELETE")).toHaveLength(1));
    expect(calls(fetcher, "DELETE")[0]![0]).toBe("/api/factories/core/layout/lines/merge%3Ebuild");
    expect(calls(fetcher, "PUT")).toHaveLength(0);
    expect(edgeD()).toBe(AUTOMATIC);
  });

  it("Given an automatic line When an end handle is double-clicked Then nothing is sent", async () => {
    // Given
    const fetcher = server({});
    await mountSelected(fetcher);

    // When
    fireEvent.doubleClick(handle("a1"));

    // Then
    expect(calls(fetcher, "PUT")).toHaveLength(0);
    expect(calls(fetcher, "DELETE")).toHaveLength(0);
  });

  it("Given a shaped line selected When Reset line is clicked Then a DELETE goes to the encoded edge and the line is automatic and disabled", async () => {
    // Given
    const fetcher = server({ "merge>build": SHAPED });
    await mountSelected(fetcher);
    await waitFor(() => expect(resetLine().disabled).toBe(false));

    // When
    fireEvent.click(resetLine());

    // Then
    await waitFor(() => expect(edgeD()).toBe(AUTOMATIC));
    expect(calls(fetcher, "DELETE")[0]![0]).toBe("/api/factories/core/layout/lines/merge%3Ebuild");
    expect(resetLine().disabled).toBe(true);
    expect(document.querySelector("[data-testid^='fe-line-handle-']")).not.toBeNull();
  });

  it("Given a server that refuses the DELETE When Reset line is clicked Then the line stays shaped and the button stays enabled", async () => {
    // Given
    const fetcher = server({ "merge>build": SHAPED }, 500);
    await mountSelected(fetcher);
    await waitFor(() => expect(resetLine().disabled).toBe(false));

    // When
    fireEvent.click(resetLine());

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-line-reset-error")).toBeTruthy());
    expect(edgeD()).toBe(SHAPED_D);
    expect(resetLine().disabled).toBe(false);
  });

  it("Given a failed Reset line note When an end handle is double-clicked and its PUT succeeds Then the note is gone", async () => {
    // Given
    const fetcher = server({ "merge>build": SHAPED }, 500);
    await mountSelected(fetcher);
    await waitFor(() => expect(resetLine().disabled).toBe(false));
    fireEvent.click(resetLine());
    await waitFor(() => expect(screen.getByTestId("fe-line-reset-error")).toBeTruthy());

    // When
    fireEvent.doubleClick(handle("a0"));

    // Then
    await waitFor(() => expect(calls(fetcher, "PUT")).toHaveLength(1));
    await waitFor(() => expect(screen.queryByTestId("fe-line-reset-error")).toBeNull());
  });

  it("Given a line shaped at both ends with bends When the a1 end handle is double-clicked Then a PUT keeps a0 and the bends with the automatic end and the line stays shaped", async () => {
    // Given
    const fetcher = server({ "merge>build": SHAPED });
    await mountSelected(fetcher);
    await waitFor(() => expect(edgeD()).toBe(SHAPED_D));

    // When
    fireEvent.doubleClick(handle("a1"));

    // Then
    await waitFor(() => expect(calls(fetcher, "PUT")).toHaveLength(1));
    expect(calls(fetcher, "PUT")[0]![0]).toBe("/api/factories/core/layout/lines/merge%3Ebuild");
    expect(sent(fetcher)).toEqual({ c: SHAPED.c, a0: SHAPED.a0, a1: { side: "r", t: 0.5 } });
    expect(calls(fetcher, "DELETE")).toHaveLength(0);
    // The automatic end of build for a last bend at (950,251) is its right side at 0.5, the end that was saved.
    expect(edgeD()).toBe(SHAPED_D);
    expect(edgeD()).not.toBe(AUTOMATIC);
    expect(document.querySelector("[data-testid^='fe-line-handle-']")).not.toBeNull();
    expect(resetLine().disabled).toBe(false);
  });

  it("Given a line with bends and only its end shaped When that end handle is double-clicked Then a PUT carries the bends with both automatic ends and no DELETE is sent", async () => {
    // Given
    const fetcher = server({ "merge>build": { c: SHAPED.c, a1: SHAPED.a1 } });
    await mountSelected(fetcher);
    await waitFor(() => expect(resetLine().disabled).toBe(false));

    // When
    fireEvent.doubleClick(handle("a1"));

    // Then
    await waitFor(() => expect(calls(fetcher, "PUT")).toHaveLength(1));
    expect(sent(fetcher)).toEqual({ c: SHAPED.c, a0: { side: "b", t: 0.5 }, a1: { side: "r", t: 0.5 } });
    expect(calls(fetcher, "DELETE")).toHaveLength(0);
  });

  it("Given a line shaped by a drag When the page is reloaded and Reset line is clicked Then the line returns to automatic", async () => {
    // Given
    const fetcher = server({});
    await mountSelected(fetcher);
    fireEvent.mouseDown(handle("seg-1"), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.mouseMove(window, { clientX: 100, clientY: 130 });
    fireEvent.mouseUp(window, { clientX: 100, clientY: 130 });
    await waitFor(() => expect(calls(fetcher, "PUT")).toHaveLength(1));
    cleanup();
    await mountSelected(fetcher);
    await waitFor(() => expect(edgeD()).toBe("M355,282 L355,334 L780,334 L780,282"));

    // When
    fireEvent.click(resetLine());

    // Then
    await waitFor(() => expect(edgeD()).toBe(AUTOMATIC));
    cleanup();
    await mountSelected(fetcher);
    expect(edgeD()).toBe(AUTOMATIC);
    expect(resetLine().disabled).toBe(true);
  });

  it("Given two saved lines When Reset line is clicked on merge to build Then merge to build is automatic and build to review keeps its saved shape", async () => {
    // Given
    const fetcher = server({ "merge>build": SHAPED, "build>review": BUILD_REVIEW });
    await mountSelected(fetcher);
    await waitFor(() => expect(buildReviewD()).toBe(BUILD_REVIEW_D));
    await waitFor(() => expect(resetLine().disabled).toBe(false));

    // When
    fireEvent.click(resetLine());

    // Then
    await waitFor(() => expect(edgeD()).toBe(AUTOMATIC));
    expect(buildReviewD()).toBe(BUILD_REVIEW_D);
  });

  it("Given a saved line and a saved position of fix When Reset line is clicked Then the line is automatic and fix stays at its saved place", async () => {
    // Given
    const fetcher = server({ "merge>build": SHAPED }, 200, { pos: { fix: [640, 372] } });
    await mountSelected(fetcher);
    await waitFor(() => expect(station("fix").style.left).toBe("640px"));
    await waitFor(() => expect(resetLine().disabled).toBe(false));

    // When
    fireEvent.click(resetLine());

    // Then
    await waitFor(() => expect(edgeD()).toBe(AUTOMATIC));
    expect(station("fix").style.left).toBe("640px");
    expect(station("fix").style.top).toBe("372px");
  });

  it("Given a line whose failed save was retried and saved When Reset line is clicked Then a DELETE is sent and no line save error shows", async () => {
    // Given
    const fetcher = server({}, 200, { putStatuses: [500, 200] });
    await mountSelected(fetcher);
    dragSegment("seg-1", 30);
    await waitFor(() => expect(screen.getByTestId("fe-line-error").textContent).toContain("merge to build"));
    fireEvent.click(screen.getByTestId("fe-line-retry"));
    await waitFor(() => expect(resetLine().disabled).toBe(false));

    // When
    fireEvent.click(resetLine());

    // Then
    await waitFor(() => expect(edgeD()).toBe(AUTOMATIC));
    expect(calls(fetcher, "DELETE")[0]![0]).toBe("/api/factories/core/layout/lines/merge%3Ebuild");
    expect(screen.queryByTestId("fe-line-error")).toBeNull();
  });

  it("Given a failed save on build to review When Reset line is clicked on merge to build Then the save error still names build to review", async () => {
    // Given
    const fetcher = server({ "merge>build": SHAPED, "build>review": BUILD_REVIEW }, 200, { putStatuses: [500] });
    await mountSelected(fetcher);
    await waitFor(() => expect(buildReviewD()).toBe(BUILD_REVIEW_D));
    fireEvent.click(screen.getByTestId("fe-line-build-review"));
    dragSegment("seg-1", 30);
    await waitFor(() => expect(screen.getByTestId("fe-line-error").textContent).toContain("build to review"));
    fireEvent.click(screen.getByTestId("fe-line-merge-build"));
    await waitFor(() => expect(resetLine().disabled).toBe(false));

    // When
    fireEvent.click(resetLine());

    // Then
    await waitFor(() => expect(edgeD()).toBe(AUTOMATIC));
    expect(screen.getByTestId("fe-line-error").textContent).toContain("build to review");
  });
});
