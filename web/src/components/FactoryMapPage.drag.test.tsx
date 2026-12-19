import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { stationMap } from "../lib/editStationMap";
import type { Answer, SentRequest } from "../lib/strictFetch";
import type { FactoryLayout } from "../types";
import { FULL, editServer, mountMap, mountEdit, setupMap, station } from "./FactoryMapPage.testkit";

setupMap();

const REVIEW_MOVED: FactoryLayout = { pos: { review: [40, 220] }, lines: {} };

// Full's edit server, whose stored layout is `stored` and whose PUTs answer `puts` in turn; it records each layout write.
function layoutServer(stored: FactoryLayout = { pos: {}, lines: {} }, puts: number[] = [200]) {
  const server = editServer();
  const writes: SentRequest[] = [];
  let put = 0;
  server.routes["GET /api/factories/full/layout"] = { status: 200, body: stored };
  server.routes["PUT /api/factories/full/layout"] = (request): Answer => {
    writes.push(request);
    return { status: puts[Math.min(put++, puts.length - 1)]!, body: request.body };
  };
  server.routes["DELETE /api/factories/full/layout"] = (request): Answer => {
    writes.push(request);
    return { status: 204 };
  };
  return { server, writes, puts: () => writes.filter((w) => w.method === "PUT") };
}

const px = (value: string) => parseInt(value, 10);
const placeOf = (name: string) => [px(station(name).style.left), px(station(name).style.top)];

function drag(name: string, dx: number, dy: number) {
  fireEvent.pointerDown(station(name), { button: 0, clientX: 100, clientY: 100 });
  fireEvent.pointerMove(window, { clientX: 100 + dx, clientY: 100 + dy });
  fireEvent.pointerUp(window, { clientX: 100 + dx, clientY: 100 + dy });
}

describe("FactoryMapPage card dragging", () => {
  it("Given edit mode When Review's card is dragged Then it moves and one PUT stores the layout with its new position", async () => {
    // Given
    const { server, puts } = layoutServer();
    await mountEdit(server);
    const [left, top] = placeOf("review");

    // When
    drag("review", 60, 30);

    // Then
    expect(placeOf("review")).toEqual([left! + 60, top! + 30]);
    await waitFor(() => expect(puts()).toHaveLength(1));
    expect(puts()[0]!.body).toEqual({ pos: { review: [left! + 60, top! + 30] }, lines: {} });
  });

  it("Given edit mode When a press on Review moves under 3px Then Review is selected and no PUT is sent", async () => {
    // Given
    const { server, writes } = layoutServer();
    await mountEdit(server);
    const before = placeOf("review");

    // When
    fireEvent.pointerDown(station("review"), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.pointerMove(window, { clientX: 102, clientY: 100 });
    fireEvent.pointerUp(window, { clientX: 102, clientY: 100 });
    fireEvent.click(station("review"));

    // Then
    expect(station("review").className).toContain("on");
    expect(placeOf("review")).toEqual(before);
    expect(writes).toEqual([]);
  });

  it("Given the map out of edit mode When Review's card is dragged Then it stays and no PUT is sent", async () => {
    // Given
    const { server, writes } = layoutServer();
    mountMap("#overview/factory=full", server.routes);
    await screen.findByTestId("station-review");
    const before = placeOf("review");

    // When
    drag("review", 60, 30);

    // Then
    expect(placeOf("review")).toEqual(before);
    expect(writes).toEqual([]);
  });
});

describe("FactoryMapPage refused card positions", () => {
  it("Given the PUT answers 500 When Review's card is dragged Then the error shows and the card is back at its old position", async () => {
    // Given
    const { server } = layoutServer(undefined, [500]);
    await mountEdit(server);
    const before = placeOf("review");

    // When
    drag("review", 60, 0);

    // Then
    expect((await screen.findByTestId("fe-position-error")).textContent).toContain("Review");
    expect(placeOf("review")).toEqual(before);
  });

  it("Given a refused position When Retry is clicked and the server accepts Then the same PUT is sent again and the error goes", async () => {
    // Given
    const { server, puts } = layoutServer(undefined, [500, 200]);
    await mountEdit(server);
    drag("review", 60, 0);
    await screen.findByTestId("fe-position-error");

    // When
    fireEvent.click(screen.getByTestId("fe-position-retry"));

    // Then
    await waitFor(() => expect(screen.queryByTestId("fe-position-error")).toBeNull());
    expect(puts().map((p) => p.body)).toEqual([puts()[0]!.body, puts()[0]!.body]);
  });
});

describe("FactoryMapPage Done editing mid-drag", () => {
  it("Given Review's card dragged and still held When Done editing is clicked and the pointer moves on Then the card stays put", async () => {
    // Given
    const { server } = layoutServer();
    await mountEdit(server);
    fireEvent.pointerDown(station("review"), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.pointerMove(window, { clientX: 100, clientY: 280 });
    fireEvent.click(screen.getByTestId("fe-done"));
    const held = placeOf("review");

    // When
    fireEvent.pointerMove(window, { clientX: 400, clientY: 400 });

    // Then
    expect(placeOf("review")).toEqual(held);
  });

  it("Given Review's card dragged 180px down and still held When Done editing is clicked and it is released Then one PUT saves that position", async () => {
    // Given
    const { server, puts } = layoutServer();
    await mountEdit(server);
    const [left, top] = placeOf("review");
    fireEvent.pointerDown(station("review"), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.pointerMove(window, { clientX: 100, clientY: 280 });

    // When
    fireEvent.click(screen.getByTestId("fe-done"));
    fireEvent.pointerUp(window, { clientX: 100, clientY: 280 });

    // Then
    await waitFor(() => expect(puts()).toHaveLength(1));
    expect(puts()[0]!.body).toEqual({ pos: { review: [left, top! + 180] }, lines: {} });
  });
});

describe("FactoryMapPage Reset layout", () => {
  it("Given Review's position is stored When Reset layout is clicked Then the layout is deleted and the cards are drawn at the computed layout", async () => {
    // Given
    const { server, writes } = layoutServer(REVIEW_MOVED);
    await mountEdit(server);
    await waitFor(() => expect(placeOf("review")).toEqual([40, 220]));

    // When
    fireEvent.click(screen.getByTestId("fe-reset-layout"));

    // Then
    await waitFor(() => expect(writes.map((w) => `${w.method} ${w.path}`)).toEqual(["DELETE /api/factories/full/layout"]));
    const computed = stationMap(FULL.stations, FULL.edges).cards.find((c) => c.name === "review")!;
    await waitFor(() => expect(placeOf("review")).toEqual([computed.x, computed.y]));
  });

  it("Given nothing is stored When edit mode opens Then Reset layout is disabled", async () => {
    // Given
    const { server } = layoutServer();

    // When
    await mountEdit(server);

    // Then
    expect((screen.getByTestId("fe-reset-layout") as HTMLButtonElement).disabled).toBe(true);
  });
});
