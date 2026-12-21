import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi, type Mock } from "vitest";
import type { Fetcher } from "../api";
import { stationFiles } from "../fixtures/oldDefinitions";
import type { FloorSnapshot } from "../issueTypes";
import { FactoryOverviewPage } from "./FactoryOverviewPage";
import { apiOf, setupOverview, station, worldSnapshot } from "./FactoryOverviewPage.testkit";

setupOverview();

describe("Factory overview station dragging", () => {
  const json = (body: unknown, status = 200) => Promise.resolve(new Response(JSON.stringify(body), { status }));
  const puts = (fetcher: Mock<Fetcher>) =>
    fetcher.mock.calls.filter(([, init]) => init?.method === "PUT");
  const fetcherWith = (putStatuses: number[]) => {
    let call = 0;
    return vi.fn<Fetcher>((url: string, init?: RequestInit) => {
      if (init?.method === "PUT") return json({}, putStatuses[Math.min(call++, putStatuses.length - 1)]);
      if (init?.method === "DELETE") return json({});
      return url.endsWith("/layout") ? json({ pos: {}, lines: {} }) : json(stationFiles("core")!);
    });
  };
  const mountDrag = (fetcher: Fetcher, editing: boolean) => {
    render(<FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey="core" factoryName="Core" api={apiOf(fetcher)} />);
    if (editing) fireEvent.click(screen.getByTestId("edit-floor"));
  };
  const drag = (name: string, dx: number, dy: number) => {
    fireEvent.mouseDown(station(name), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.mouseMove(window, { clientX: 100 + dx, clientY: 100 + dy });
    fireEvent.mouseUp(window, { clientX: 100 + dx, clientY: 100 + dy });
  };
  const px = (value: string) => parseInt(value, 10);

  afterEach(() => {
    window.location.hash = "";
  });

  it("Given edit mode When a card is dragged Then it moves and a PUT with the new position is sent", async () => {
    // Given
    const fetcher = fetcherWith([200]);
    mountDrag(fetcher, true);
    const left = px(station("review").style.left);
    const top = px(station("review").style.top);

    // When
    drag("review", 60, 30);

    // Then
    expect(station("review").style.left).toBe(`${left + 60}px`);
    expect(station("review").style.top).toBe(`${top + 30}px`);
    await waitFor(() => expect(puts(fetcher)).toHaveLength(1));
    const [url, init] = puts(fetcher)[0]!;
    expect(url).toBe("/api/factories/core/layout/pos/review");
    expect(init!.body).toBe(JSON.stringify([left + 60, top + 30]));
  });

  it("Given a card drag in progress When Done editing is clicked and the mouse moves again Then the card stays put", () => {
    // Given
    mountDrag(fetcherWith([200]), true);
    fireEvent.mouseDown(station("review"), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.mouseMove(window, { clientX: 100, clientY: 280 });
    fireEvent.click(screen.getByTestId("fe-done"));
    const left = station("review").style.left;
    const top = station("review").style.top;

    // When
    fireEvent.mouseMove(window, { clientX: 400, clientY: 400 });

    // Then
    expect(station("review").style.left).toBe(left);
    expect(station("review").style.top).toBe(top);
  });

  it("Given a card dragged 180px down and still held When Done editing is clicked and the mouse is released Then one PUT saves that position", async () => {
    // Given
    const fetcher = fetcherWith([200]);
    mountDrag(fetcher, true);
    const left = px(station("review").style.left);
    const top = px(station("review").style.top);
    fireEvent.mouseDown(station("review"), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.mouseMove(window, { clientX: 100, clientY: 280 });

    // When
    fireEvent.click(screen.getByTestId("fe-done"));
    fireEvent.mouseUp(window, { clientX: 100, clientY: 280 });

    // Then
    await waitFor(() => expect(puts(fetcher)).toHaveLength(1));
    expect(puts(fetcher)[0]![1]!.body).toBe(JSON.stringify([left, top + 180]));
  });

  it("Given edit mode When a press moves under 3px Then the station is selected and no PUT is sent", () => {
    // Given
    const fetcher = fetcherWith([200]);
    mountDrag(fetcher, true);
    const left = station("review").style.left;

    // When
    fireEvent.mouseDown(station("review"), { button: 0, clientX: 100, clientY: 100 });
    fireEvent.mouseMove(window, { clientX: 102, clientY: 100 });
    fireEvent.mouseUp(window, { clientX: 102, clientY: 100 });
    fireEvent.click(station("review"));

    // Then
    expect(screen.getByTestId("fe-tip").textContent).toContain("Delete removes the station");
    expect(station("review").style.left).toBe(left);
    expect(puts(fetcher)).toHaveLength(0);
  });

  it("Given a save that fails When a card is dragged Then an error with Retry shows and the card stays put", async () => {
    // Given
    mountDrag(fetcherWith([500]), true);
    const left = px(station("review").style.left);

    // When
    drag("review", 60, 0);

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-position-retry")).toBeTruthy());
    expect(screen.getByTestId("fe-position-error").textContent).toContain("review");
    expect(station("review").style.left).toBe(`${left + 60}px`);
  });

  it("Given a card whose position save failed When Done editing is clicked Then the read-only map draws the card at its saved spot", async () => {
    // Given
    mountDrag(fetcherWith([500]), true);
    const left = station("review").style.left;
    drag("review", 60, 0);
    await waitFor(() => expect(screen.getByTestId("fe-position-retry")).toBeTruthy());

    // When
    fireEvent.click(screen.getByTestId("fe-done"));

    // Then
    expect(station("review").style.left).toBe(left);
  });

  it("Given a failed save When Retry is clicked and the server accepts Then the PUT is repeated and the error goes", async () => {
    // Given
    const fetcher = fetcherWith([500, 200]);
    mountDrag(fetcher, true);
    drag("review", 60, 0);
    await waitFor(() => expect(screen.getByTestId("fe-position-retry")).toBeTruthy());

    // When
    fireEvent.click(screen.getByTestId("fe-position-retry"));

    // Then
    await waitFor(() => expect(screen.queryByTestId("fe-position-error")).toBeNull());
    expect(puts(fetcher)).toHaveLength(2);
    expect(puts(fetcher)[1]![1]).toEqual(puts(fetcher)[0]![1]);
  });

  it("Given a failed save of one card When a second card's save fails too Then the notice names both cards", async () => {
    // Given
    mountDrag(fetcherWith([500]), true);
    drag("review", 60, 0);
    await waitFor(() => expect(screen.getByTestId("fe-position-error").textContent).toContain("review"));

    // When
    drag("fix", 0, 40);

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-position-error").textContent).toContain("fix"));
    expect(screen.getByTestId("fe-position-error").textContent).toContain("review");
  });

  it("Given two cards whose saves failed When Retry is clicked and the server accepts Then both positions are saved again and the error goes", async () => {
    // Given
    const fetcher = fetcherWith([500, 500, 200]);
    mountDrag(fetcher, true);
    drag("review", 60, 0);
    await waitFor(() => expect(screen.getByTestId("fe-position-error").textContent).toContain("review"));
    drag("fix", 0, 40);
    await waitFor(() => expect(screen.getByTestId("fe-position-error").textContent).toContain("fix"));

    // When
    fireEvent.click(screen.getByTestId("fe-position-retry"));

    // Then
    await waitFor(() => expect(screen.queryByTestId("fe-position-error")).toBeNull());
    const retried = puts(fetcher).slice(2).map(([url, init]) => [url, init!.body]);
    expect(retried).toEqual(expect.arrayContaining(puts(fetcher).slice(0, 2).map(([url, init]) => [url, init!.body])));
  });

  it("Given a failed save When Reset layout succeeds Then the error and Retry go and no further PUT is sent", async () => {
    // Given
    const fetcher = fetcherWith([500, 200]);
    mountDrag(fetcher, true);
    drag("review", 60, 0);
    await waitFor(() => expect(screen.getByTestId("fe-position-retry")).toBeTruthy());

    // When
    fireEvent.click(screen.getByTestId("fe-reset-layout"));

    // Then
    await waitFor(() => expect(screen.queryByTestId("fe-position-error")).toBeNull());
    expect(screen.queryByTestId("fe-position-retry")).toBeNull();
    expect(puts(fetcher)).toHaveLength(1);
  });

  it("Given the normal map When a card is dragged Then it does not move and no PUT is sent", () => {
    // Given
    const fetcher = fetcherWith([200]);
    mountDrag(fetcher, false);
    const left = station("review").style.left;

    // When
    drag("review", 60, 30);

    // Then
    expect(station("review").style.left).toBe(left);
    expect(puts(fetcher)).toHaveLength(0);
  });

  describe("draft stations", () => {
    const base = () => worldSnapshot(["overview"]);
    const goneLive = (): FloorSnapshot => {
      const live = base();
      return { ...live, stations: [...live.stations, { name: "station-1", title: "Station 1", agent: true }] };
    };
    const mountWithDraftStation = async (fetcher: Fetcher) => {
      const view = render(<FactoryOverviewPage snapshot={base()} onSelect={vi.fn()} factoryKey="core" factoryName="Core" api={apiOf(fetcher)} />);
      fireEvent.click(screen.getByTestId("edit-floor"));
      await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-add").disabled).toBe(false));
      fireEvent.click(screen.getByTestId("fe-add"));
      const again = (snapshot: FloorSnapshot) =>
        view.rerender(<FactoryOverviewPage snapshot={snapshot} onSelect={vi.fn()} factoryKey="core" factoryName="Core" api={apiOf(fetcher)} />);
      return again;
    };

    const keptPositions = (): unknown => {
      const kept: unknown = JSON.parse(localStorage.getItem("factoryDraft.core")!);
      return typeof kept === "object" && kept !== null && "positions" in kept ? kept.positions : undefined;
    };

    it("Given an added station dragged 60px right and 30px down When the page is rendered again in edit mode Then its card is at the dragged spot", async () => {
      // Given
      const fetcher = fetcherWith([200]);
      await mountWithDraftStation(fetcher);
      const left = px(station("station-1").style.left);
      const top = px(station("station-1").style.top);
      drag("station-1", 60, 30);
      cleanup();

      // When
      mountDrag(fetcher, true);

      // Then
      await waitFor(() => expect(station("station-1").style.left).toBe(`${left + 60}px`));
      expect(station("station-1").style.top).toBe(`${top + 30}px`);
    });

    it("Given an added station When it is dragged 60px right and 30px down Then the kept core draft holds only its dragged position", async () => {
      // Given
      await mountWithDraftStation(fetcherWith([200]));
      const left = px(station("station-1").style.left);
      const top = px(station("station-1").style.top);

      // When
      drag("station-1", 60, 30);

      // Then
      expect(keptPositions()).toEqual({ "station-1": [left + 60, top + 30] });
    });

    it("Given a dragged added station When Reset layout is clicked Then the kept core draft holds no positions", async () => {
      // Given
      await mountWithDraftStation(fetcherWith([200]));
      drag("station-1", 60, 30);

      // When
      fireEvent.click(screen.getByTestId("fe-reset-layout"));

      // Then
      await waitFor(() => expect(keptPositions()).toEqual({}));
    });

    it("Given an added station dragged 60px right When Discard changes is confirmed Then the station is gone from the map", async () => {
      // Given
      await mountWithDraftStation(fetcherWith([200]));
      drag("station-1", 60, 0);
      fireEvent.click(screen.getByTestId("fe-discard"));

      // When
      fireEvent.click(screen.getByTestId("fe-discard-confirm"));

      // Then
      expect(screen.queryByTestId("station-station-1")).toBeNull();
      expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed");
    });

    it("Given a dragged added station When Discard changes is confirmed and the station appears live Then no PUT carries its draft position", async () => {
      // Given
      const fetcher = fetcherWith([200]);
      const showSnapshot = await mountWithDraftStation(fetcher);
      drag("station-1", 60, 30);
      fireEvent.click(screen.getByTestId("fe-discard"));
      fireEvent.click(screen.getByTestId("fe-discard-confirm"));

      // When
      showSnapshot(goneLive());

      // Then
      expect(puts(fetcher)).toHaveLength(0);
    });

    it("Given a draft-only station When it is dragged Then it moves and no PUT is sent", async () => {
      // Given
      const fetcher = fetcherWith([200]);
      await mountWithDraftStation(fetcher);
      const left = px(station("station-1").style.left);

      // When
      drag("station-1", 60, 0);

      // Then
      expect(station("station-1").style.left).toBe(`${left + 60}px`);
      expect(puts(fetcher)).toHaveLength(0);
    });

    it("Given a dragged draft station When it appears in the live definition Then one PUT carries its draft position", async () => {
      // Given
      const fetcher = fetcherWith([200]);
      const showSnapshot = await mountWithDraftStation(fetcher);
      const left = px(station("station-1").style.left);
      const top = px(station("station-1").style.top);
      drag("station-1", 60, 30);

      // When
      showSnapshot(goneLive());

      // Then
      await waitFor(() => expect(puts(fetcher)).toHaveLength(1));
      const [url, init] = puts(fetcher)[0]!;
      expect(url).toBe("/api/factories/core/layout/pos/station-1");
      expect(init!.body).toBe(JSON.stringify([left + 60, top + 30]));
    });

    it("Given a dragged draft station that appeared live When the snapshot updates again Then no second PUT is sent", async () => {
      // Given
      const fetcher = fetcherWith([200]);
      const showSnapshot = await mountWithDraftStation(fetcher);
      drag("station-1", 60, 30);
      showSnapshot(goneLive());
      await waitFor(() => expect(puts(fetcher)).toHaveLength(1));

      // When
      showSnapshot(goneLive());

      // Then
      expect(puts(fetcher)).toHaveLength(1);
    });

    it("Given a dragged draft station When the snapshot updates without it Then no PUT is sent", async () => {
      // Given
      const fetcher = fetcherWith([200]);
      const showSnapshot = await mountWithDraftStation(fetcher);
      drag("station-1", 60, 30);

      // When
      showSnapshot(base());

      // Then
      expect(puts(fetcher)).toHaveLength(0);
    });

    it("Given a dragged draft station When Reset layout is clicked and the station appears live Then no PUT is sent", async () => {
      // Given
      const fetcher = fetcherWith([200]);
      const showSnapshot = await mountWithDraftStation(fetcher);
      drag("station-1", 60, 30);
      fireEvent.click(screen.getByTestId("fe-reset-layout"));
      await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-reset-layout").disabled).toBe(true));

      // When
      showSnapshot(goneLive());

      // Then
      expect(puts(fetcher)).toHaveLength(0);
    });

    it("Given a dragged draft station When it is deleted and the station appears live Then no PUT is sent", async () => {
      // Given
      const fetcher = fetcherWith([200]);
      const showSnapshot = await mountWithDraftStation(fetcher);
      drag("station-1", 60, 30);
      fireEvent.click(station("station-1"));
      fireEvent.click(station("station-1"));
      fireEvent.click(screen.getByTestId("fe-delete"));

      // When
      showSnapshot(goneLive());

      // Then
      expect(puts(fetcher)).toHaveLength(0);
    });
  });
});
