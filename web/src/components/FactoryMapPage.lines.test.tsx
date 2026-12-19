import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { stationMap } from "../lib/editStationMap";
import type { Answer, SentRequest } from "../lib/strictFetch";
import type { FactoryLayout, LineShape } from "../types";
import { FULL, editServer, mountMap, mountEdit, setupMap } from "./FactoryMapPage.testkit";

setupMap();

const LINE_PATH = "/api/factories/full/layout/lines/merge%3Ebuild";
const COMPUTED = stationMap(FULL.stations, FULL.edges).arrows.find((a) => a.from === "merge" && a.to === "build")!.d;
// Merge to Build drawn 30px lower than its computed path, under the cards.
const SHAPED: LineShape = {
  c: [
    [835, 356],
    [0, 356],
    [0, 99],
  ],
  a0: { side: "b", t: 0.5 },
  a1: { side: "l", t: 0.5 },
};
const SHAPED_D = "M835,138 L835,356 L0,356 L0,99 L280,99";

// Full's edit server, whose stored layout is `stored`, whose PUTs answer `puts` in turn and whose line DELETE answers
// `deleted`; it records each layout write.
function layoutServer(stored: FactoryLayout = { pos: {}, lines: {} }, puts: number[] = [200], deleted = 204) {
  const server = editServer();
  const writes: SentRequest[] = [];
  let put = 0;
  server.routes["GET /api/factories/full/layout"] = { status: 200, body: stored };
  server.routes["PUT /api/factories/full/layout"] = (request): Answer => {
    writes.push(request);
    return { status: puts[Math.min(put++, puts.length - 1)]!, body: request.body };
  };
  server.routes[`DELETE ${LINE_PATH}`] = (request): Answer => {
    writes.push(request);
    return { status: deleted };
  };
  return { server, writes, puts: () => writes.filter((w) => w.method === "PUT") };
}

const edgeD = () => document.querySelector("svg.edges path[data-edge='merge>build']")!.getAttribute("d");
const handle = (id: string) => screen.getByTestId(`fe-line-handle-${id}`);

function drag(id: string, dx: number, dy: number) {
  fireEvent.pointerDown(handle(id), { button: 0, clientX: 100, clientY: 100 });
  fireEvent.pointerMove(window, { clientX: 100 + dx, clientY: 100 + dy });
  fireEvent.pointerUp(window, { clientX: 100 + dx, clientY: 100 + dy });
}

describe("FactoryMapPage line selection", () => {
  it("Given edit mode When the Merge to Build line is clicked Then it is selected, its handles show and the hash names it", async () => {
    // Given
    const { server } = layoutServer();
    await mountEdit(server);

    // When
    fireEvent.click(screen.getByTestId("fe-line-merge-build"));

    // Then
    expect(document.querySelector("svg.edges path[data-edge='merge>build']")!.getAttribute("class")).toBe("fe-line-on");
    expect([handle("a0"), handle("s1"), handle("s2"), handle("a1")]).toHaveLength(4);
    expect(window.location.hash).toContain("line=merge,build");
  });

  it("Given edit mode When the conflict label is clicked Then its line is selected", async () => {
    // Given
    const { server } = layoutServer();
    await mountEdit(server);

    // When
    fireEvent.click(screen.getByTestId("edge-label-conflict"));

    // Then
    expect(handle("a1")).toBeTruthy();
    expect(window.location.hash).toContain("line=merge,build");
  });

  it("Given the map out of edit mode When the Merge to Build line is clicked Then nothing is selected", async () => {
    // Given
    const { server } = layoutServer();
    mountMap("#overview/factory=full", server.routes);
    await screen.findByTestId("station-merge");

    // When
    fireEvent.click(document.querySelector("svg.edges path[data-edge='merge>build']")!);

    // Then
    expect(document.querySelectorAll(".fe-line-on, [data-testid^='fe-line-handle-']")).toHaveLength(0);
    expect(window.location.hash).not.toContain("line=");
  });

  it("Given a hash naming the Merge to Build line in edit mode When the page opens Then that line is selected", async () => {
    // Given
    const { server } = layoutServer();

    // When
    await mountEdit(server, "#overview/factory=full/edit/line=merge,build");

    // Then
    expect(handle("a0")).toBeTruthy();
  });

  it("Given the design's line=merge:build in edit mode When the page opens Then that line is selected", async () => {
    // Given the stored layout server
    const { server } = layoutServer();

    // When the page opens on the hash with the ends joined by a colon
    await mountEdit(server, "#overview/factory=full/edit/line=merge:build");

    // Then the line's end handle is drawn
    expect(handle("a1")).toBeTruthy();
  });
});

describe("FactoryMapPage line shaping", () => {
  it("Given the Merge to Build line selected When its bottom segment is dragged 30 down Then one PUT stores its new corners", async () => {
    // Given
    const { server, puts } = layoutServer();
    await mountEdit(server, "#overview/factory=full/edit/line=merge,build");

    // When
    drag("s1", 4, 30);

    // Then
    expect(edgeD()).toBe(SHAPED_D);
    await waitFor(() => expect(puts()).toHaveLength(1));
    expect(puts()[0]!.body).toEqual({ pos: {}, lines: { "merge>build": SHAPED } });
  });

  it("Given a line PUT that answers 500 When the bottom segment is dragged Then the line is back on its path and the error shows", async () => {
    // Given
    const { server, puts } = layoutServer(undefined, [500]);
    await mountEdit(server, "#overview/factory=full/edit/line=merge,build");

    // When
    drag("s1", 0, 30);

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-line-error").textContent).toBe("Could not save the line Merge to Build"));
    expect(puts()).toHaveLength(1);
    expect(edgeD()).toBe(COMPUTED);
  });

  it("Given the Merge to Build line selected When its handle moves under 3px Then nothing is sent", async () => {
    // Given
    const { server, writes } = layoutServer();
    await mountEdit(server, "#overview/factory=full/edit/line=merge,build");

    // When
    drag("s1", 0, 2);

    // Then
    expect(edgeD()).toBe(COMPUTED);
    expect(writes).toEqual([]);
  });
});

describe("FactoryMapPage Reset line", () => {
  it("Given a stored shape for Merge to Build When Reset line is clicked Then a DELETE goes to the line and it is drawn on its computed path", async () => {
    // Given
    const { server, writes } = layoutServer({ pos: {}, lines: { "merge>build": SHAPED } });
    await mountEdit(server, "#overview/factory=full/edit/line=merge,build");
    await waitFor(() => expect(edgeD()).toBe(SHAPED_D));

    // When
    fireEvent.click(screen.getByTestId("fe-reset-line"));

    // Then
    await waitFor(() => expect(edgeD()).toBe(COMPUTED));
    expect(writes.map((w) => `${w.method} ${w.path}`)).toEqual([`DELETE ${LINE_PATH}`]);
  });

  it("Given a line with no stored shape When it is selected Then Reset line is disabled", async () => {
    // Given
    const { server } = layoutServer();
    await mountEdit(server);

    // When
    fireEvent.click(screen.getByTestId("fe-line-merge-build"));

    // Then
    expect((screen.getByTestId("fe-reset-line") as HTMLButtonElement).disabled).toBe(true);
  });

  it("Given a DELETE that answers 500 When Reset line is clicked Then the line keeps its shape and the note shows", async () => {
    // Given
    const { server } = layoutServer({ pos: {}, lines: { "merge>build": SHAPED } }, [200], 500);
    await mountEdit(server, "#overview/factory=full/edit/line=merge,build");
    await waitFor(() => expect(edgeD()).toBe(SHAPED_D));

    // When
    fireEvent.click(screen.getByTestId("fe-reset-line"));

    // Then
    await screen.findByTestId("fe-line-reset-error");
    expect(edgeD()).toBe(SHAPED_D);
  });

  it("Given only a line shape is stored When edit mode opens Then Reset layout is disabled, as no card is moved", async () => {
    // Given
    const { server } = layoutServer({ pos: {}, lines: { "merge>build": SHAPED } });

    // When
    await mountEdit(server);

    // Then
    await waitFor(() => expect(edgeD()).toBe(SHAPED_D));
    expect((screen.getByTestId("fe-reset-layout") as HTMLButtonElement).disabled).toBe(true);
  });
});
