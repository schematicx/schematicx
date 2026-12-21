import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Fetcher } from "../api";
import { CORE_LAYOUT } from "../fixtures/oldFloors";
import type { WorkItem } from "../issueTypes";
import { stationMap } from "../lib/stationMap";
import { FactoryOverviewPage } from "./FactoryOverviewPage";
import { layoutApi, mount, nothingStored, setupOverview, station, stationButton, ticket, worldSnapshot } from "./FactoryOverviewPage.testkit";

setupOverview();

describe("Factory overview page", () => {
  it("Given the overview scene of floor core When rendered Then the pill reads Live · 5 open", () => {
    // Given
    const snapshot = worldSnapshot(["overview"]);

    // When
    mount(snapshot);

    // Then
    expect(screen.getByTestId("live-pill").textContent).toBe("Live · 5 open");
  });

  it("Given core's map named Features When rendered Then the breadcrumb reads Factory Overview › Features floor with the floor current", () => {
    // Given
    const snapshot = worldSnapshot(["overview"]);

    // When
    render(<FactoryOverviewPage snapshot={snapshot} onSelect={vi.fn()} factoryKey="core" factoryName="Features" api={nothingStored} />);

    // Then
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Features floor");
    expect(screen.getByTestId("crumb-floor").getAttribute("aria-current")).toBe("page");
  });

  it("Given core's map When rendered Then the breadcrumb has no Esc hint and no back chevron", () => {
    // Given
    const snapshot = worldSnapshot(["overview"]);

    // When
    mount(snapshot);

    // Then
    expect(screen.queryByTestId("crumb-esc")).toBeNull();
    expect(screen.getByTestId("breadcrumb").querySelector("kbd")).toBeNull();
    expect(screen.getByTestId("breadcrumb").textContent).not.toContain("‹");
  });

  it("Given core's map When the Factory Overview crumb is clicked Then the building is asked for", () => {
    // Given
    const onBuilding = vi.fn();
    render(<FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey="core" api={nothingStored} onBuilding={onBuilding} />);

    // When
    fireEvent.click(screen.getByTestId("crumb-overview"));

    // Then
    expect(onBuilding).toHaveBeenCalledTimes(1);
  });

  it("Given open and done tickets When rendered Then done tickets are not counted", () => {
    // Given
    const snapshot = { ...worldSnapshot([]), workItems: [ticket(1, "running"), ticket(2, "done"), ticket(3, "needs-input"), ticket(4, "done")] };

    // When
    mount(snapshot);

    // Then
    expect(screen.getByTestId("live-pill").textContent).toBe("Live · 2 open");
  });

  it("Given a snapshot with no tickets When rendered Then the pill reads Live · 0 open and the cards are still drawn", () => {
    // Given
    const snapshot = { ...worldSnapshot([]), workItems: [] };

    // When
    mount(snapshot);

    // Then
    expect(screen.getByTestId("live-pill").textContent).toBe("Live · 0 open");
    expect(document.querySelectorAll("[data-testid^='station-']").length).toBe(snapshot.stations.length + 1);
  });

  it("Given the beltify-factory graph When rendered Then each station is a card with its title and edges carry outcome labels", () => {
    // Given
    const snapshot = worldSnapshot([]);

    // When
    mount(snapshot);

    // Then
    expect(station("triage").textContent).toContain("Triage");
    expect(station("done").textContent).toContain("Done");
    expect(screen.getByTestId("edge-label-xs-s").textContent).toBe("xs · s");
    expect(document.querySelectorAll("svg.edges path[data-edge]").length).toBe(12);
  });

  const mountWithLayout = (fetcher: Fetcher) => mount(worldSnapshot([]), layoutApi(fetcher));
  const edgeD = (edge: string) => document.querySelector(`svg.edges path[data-edge='${edge}']`)!.getAttribute("d");

  it("Given a saved layout moving fix When rendered Then the fix card sits at the saved place and the other cards stay", async () => {
    // Given
    const fetcher = vi.fn(() => Promise.resolve(new Response(JSON.stringify(CORE_LAYOUT), { status: 200 })));

    // When
    mountWithLayout(fetcher);

    // Then
    await waitFor(() => expect(station("fix").style.left).toBe("640px"));
    expect(station("fix").style.top).toBe("372px");
    expect(station("triage").style.left).toBe("40px");
    expect(fetcher).toHaveBeenCalledWith("/api/factories/core/layout");
  });

  it("Given a saved shape for merge to build When rendered Then that line follows the saved corners", async () => {
    // Given
    const fetcher = vi.fn(() => Promise.resolve(new Response(JSON.stringify(CORE_LAYOUT), { status: 200 })));

    // When
    mountWithLayout(fetcher);

    // Then
    await waitFor(() => expect(edgeD("merge>build")).toBe("M355,282 L355,470 L835,470 L835,282"));
  });

  it("Given the layout request answers 404 When rendered Then the map is the automatic one", async () => {
    // Given
    const plain = stationMap(worldSnapshot([]).stations, worldSnapshot([]).edges, worldSnapshot([]).final);
    const fetcher = vi.fn(() => Promise.resolve(new Response("{}", { status: 404 })));

    // When
    mountWithLayout(fetcher);

    // Then
    await waitFor(() => expect(fetcher).toHaveBeenCalled());
    const fix = plain.cards.find((c) => c.name === "fix")!;
    expect(station("fix").style.left).toBe(`${fix.x}px`);
    expect(edgeD("merge>build")).toBe(plain.arrows.find((a) => a.from === "merge" && a.to === "build")!.d);
  });

  it("Given the layout request fails When rendered Then the automatic map is drawn and nothing throws", async () => {
    // Given
    const plain = stationMap(worldSnapshot([]).stations, worldSnapshot([]).edges, worldSnapshot([]).final);
    const fetcher = vi.fn(() => Promise.reject(new Error("offline")));

    // When
    mountWithLayout(fetcher);

    // Then
    await waitFor(() => expect(fetcher).toHaveBeenCalled());
    const fix = plain.cards.find((c) => c.name === "fix")!;
    expect(station("fix").style.top).toBe(`${fix.y}px`);
  });

  it("Given a station with a role or waitsFor and one with neither When rendered Then only the first has a second line", () => {
    // Given
    const snapshot = worldSnapshot([]);

    // When
    mount(snapshot);

    // Then
    expect(station("spec").querySelector(".station-meta")!.textContent).toBe("spec");
    expect(station("spec_review").querySelector(".station-meta")!.textContent).toBe("waits for spec_pr_approved");
    expect(station("plan").querySelector(".station-meta")).toBeNull();
  });

  const at = (name: string, number: number, status: WorkItem["status"]): WorkItem => ({ ...ticket(number, status), currentStation: name });
  const withTickets = (...tickets: WorkItem[]) => ({ ...worldSnapshot([]), workItems: tickets });

  it("Given a held work item with blockers [12] at a station When rendered Then the card shows no Blocked by text and no run indicator", () => {
    // Given
    const snapshot = withTickets({ ...at("triage", 1, "held"), blockers: [12] });

    // When
    mount(snapshot);

    // Then
    expect(station("triage").textContent).not.toContain("Blocked by");
    expect(station("triage").className).not.toMatch(/\b(run|breathe)\b/);
    expect(station("triage").querySelector("i.running")).toBeNull();
  });

  it("Given an idle ticket with no blockers When rendered Then the card has no extra meta line", () => {
    // Given
    const snapshot = withTickets(at("triage", 1, "idle"));

    // When
    mount(snapshot);

    // Then
    expect(station("triage").querySelector(".station-meta")).toBeNull();
  });

  it("Given three open tickets C-1, C-2 and C-3 at one station When rendered Then two chips show their refs and +1 shows", () => {
    // Given
    const snapshot = withTickets(at("spec", 1, "idle"), at("spec", 2, "idle"), at("spec", 3, "idle"));

    // When
    mount(snapshot);

    // Then
    expect(station("spec").querySelectorAll("button.chip").length).toBe(2);
    expect(screen.getByTestId("chip-more-spec").textContent).toBe("+1");
    expect(screen.getByTestId("chip-t1").textContent).toBe("C-1");
  });

  it("Given two open tickets at one station When rendered Then there is no +n chip", () => {
    // Given
    const snapshot = withTickets(at("spec", 1, "idle"), at("spec", 2, "running"));

    // When
    mount(snapshot);

    // Then
    expect(station("spec").querySelectorAll("button.chip").length).toBe(2);
    expect(screen.queryByTestId("chip-more-spec")).toBeNull();
  });

  it("Given an open and a done ticket at a station When a chip is clicked Then onSelect gets the ticket and done has no chip", () => {
    // Given
    const onSelect = vi.fn();
    render(<FactoryOverviewPage snapshot={withTickets(at("spec", 1, "idle"), at("spec", 2, "done"))} onSelect={onSelect} factoryKey="core" api={nothingStored} />);

    // When
    fireEvent.click(screen.getByTestId("chip-t1"));

    // Then
    expect(onSelect).toHaveBeenCalledWith("t1");
    expect(screen.queryByTestId("chip-t2")).toBeNull();
  });

  it("Given a running ticket at a station When rendered Then the card has the breathing running outline", () => {
    // Given
    const snapshot = withTickets(at("spec", 1, "running"));

    // When
    mount(snapshot);

    // Then
    expect(station("spec").classList.contains("run")).toBe(true);
    expect(station("spec").classList.contains("breathe")).toBe(true);
  });

  it("Given a needs-input ticket at a station When rendered Then the card has a still waiting outline", () => {
    // Given
    const snapshot = withTickets(at("spec", 1, "needs-input"));

    // When
    mount(snapshot);

    // Then
    expect(station("spec").classList.contains("need")).toBe(true);
    expect(station("spec").classList.contains("breathe")).toBe(false);
  });

  it("Given a failed ticket at a station When rendered Then the card has a still failed outline", () => {
    // Given
    const snapshot = withTickets(at("spec", 1, "failed"));

    // When
    mount(snapshot);

    // Then
    expect(station("spec").classList.contains("fail")).toBe(true);
    expect(station("spec").classList.contains("breathe")).toBe(false);
  });

  it("Given a running and a failed ticket at a station When rendered Then the running outline wins", () => {
    // Given
    const snapshot = withTickets(at("spec", 1, "failed"), at("spec", 2, "running"));

    // When
    mount(snapshot);

    // Then
    expect(station("spec").classList.contains("run")).toBe(true);
    expect(station("spec").classList.contains("fail")).toBe(false);
  });

  it("Given a station with no tickets When rendered Then it has no outline class", () => {
    // Given
    const snapshot = withTickets(at("spec", 1, "running"));

    // When
    mount(snapshot);

    // Then
    expect(station("plan").className).toBe("station");
  });

  const withoutIssue: WorkItem = { ...at("triage", 70, "idle"), id: "C-70", ref: "C-70", number: undefined, title: "Tidy the billing settings copy" };

  it("Given a work item C-70 without an issue at Triage When core's map shows Then its chip reads its ref C-70", () => {
    // Given
    const snapshot = withTickets(withoutIssue);

    // When
    mount(snapshot);

    // Then
    expect(screen.getByTestId("chip-C-70").textContent).toBe("C-70");
  });

  it("Given a work item C-70 without an issue at Triage When Triage's card is clicked Then its panel row reads its ref and title", () => {
    // Given
    mount(withTickets(withoutIssue));

    // When
    fireEvent.click(station("triage"));

    // Then
    expect(screen.getByTestId("station-panel-row-C-70").textContent).toBe("C-70 Tidy the billing settings copy");
  });

  it("Given two open tickets at a station When its card is clicked Then a panel lists both and clicking one calls onSelect", () => {
    // Given
    const onSelect = vi.fn();
    render(<FactoryOverviewPage snapshot={withTickets(at("spec", 1, "idle"), at("spec", 2, "running"))} onSelect={onSelect} factoryKey="core" api={nothingStored} />);

    // When
    fireEvent.click(station("spec"));
    fireEvent.click(screen.getByTestId("station-panel-row-t2"));

    // Then
    expect(screen.getByTestId("station-panel-row-t1").textContent).toContain("Ticket 1");
    expect(onSelect).toHaveBeenCalledWith("t2");
  });

  it("Given a held ticket at a station When its card is clicked Then its panel row shows the held dot", () => {
    // Given
    mount(withTickets(at("spec", 1, "held")));

    // When
    fireEvent.click(station("spec"));

    // Then
    expect(screen.getByTestId("station-panel-row-t1").querySelector(".panel-dot")?.className).toBe("panel-dot held");
  });

  it.each(["Enter", " "])("Given a focused station card When %j is pressed Then the panel opens", (key) => {
    // Given
    mount(withTickets(at("spec", 1, "idle")));

    // When
    fireEvent.keyDown(stationButton("spec"), { key });

    // Then
    expect(screen.getByTestId("station-panel-row-t1")).toBeTruthy();
  });

  it("Given a station panel opened from its focused card When Escape is pressed on the card Then the panel closes", () => {
    // Given
    mount(withTickets(at("spec", 1, "idle")));
    fireEvent.keyDown(stationButton("spec"), { key: "Enter" });

    // When
    fireEvent.keyDown(stationButton("spec"), { key: "Escape" });

    // Then
    expect(screen.queryByTestId("station-panel")).toBeNull();
  });

  it("Given no station selected When Escape is pressed on a focused card Then no panel opens and the key's default action is kept", () => {
    // Given
    mount(withTickets(at("spec", 1, "idle")));

    // When
    const notPrevented = fireEvent.keyDown(stationButton("spec"), { key: "Escape" });

    // Then
    expect(notPrevented).toBe(true);
    expect(screen.queryByTestId("station-panel")).toBeNull();
  });

  it("Given a station card When Enter is pressed on a chip inside it Then the panel stays closed", () => {
    // Given
    mount(withTickets(at("spec", 1, "idle")));

    // When
    fireEvent.keyDown(screen.getByTestId("chip-t1"), { key: "Enter" });

    // Then
    expect(screen.queryByTestId("station-panel")).toBeNull();
  });

  it("Given Triage starting on an issue label and by hand When its card is clicked Then the panel lists both under Starts on", () => {
    // Given
    mount(worldSnapshot(["overview"]));

    // When
    fireEvent.click(station("triage"));

    // Then
    expect([screen.getByTestId("station-panel-trigger-0").textContent, screen.getByTestId("station-panel-trigger-1").textContent]).toEqual([
      "issuefactory:triage",
      "manual",
    ]);
  });

  it("Given core's map zoomed to 80% When Review's card is clicked and then closed Then the hash keeps the zoom and drops the station", () => {
    // Given
    window.location.hash = "#overview/factory=core/zoom=80";
    mount(worldSnapshot(["overview"]));

    // When
    fireEvent.click(station("review"));
    const opened = window.location.hash;
    fireEvent.click(screen.getByTestId("station-panel-close"));

    // Then
    expect([opened, window.location.hash]).toEqual(["#overview/factory=core/zoom=80/station=review", "#overview/factory=core/zoom=80"]);
  });

  it("Given a station with no tickets When its card is clicked Then the panel shows an empty message", () => {
    // Given
    const snapshot = withTickets(at("spec", 1, "idle"));
    mount(snapshot);

    // When
    fireEvent.click(station("plan"));

    // Then
    expect(screen.getByTestId("station-panel-empty").textContent).toBe("No open work items at this station");
    expect(document.querySelectorAll("[data-testid^='station-panel-row-']").length).toBe(0);
  });

  it("Given an open panel When close is clicked Then the panel is gone", () => {
    // Given
    mount(withTickets(at("spec", 1, "idle")));
    fireEvent.click(station("spec"));

    // When
    fireEvent.click(screen.getByTestId("station-panel-close"));

    // Then
    expect(screen.queryByTestId("station-panel")).toBeNull();
  });

  it("Given the page at 100 percent When minus is clicked twice Then the zoom reads 80%", () => {
    // Given
    mount(withTickets());

    // When
    fireEvent.click(screen.getByTestId("zoom-minus"));
    fireEvent.click(screen.getByTestId("zoom-minus"));

    // Then
    expect(screen.getByTestId("zoom-value").textContent).toBe("80%");
  });

  it("Given the page When minus is clicked ten times Then the zoom stops at 50%", () => {
    // Given
    mount(withTickets());

    // When
    for (let i = 0; i < 10; i++) fireEvent.click(screen.getByTestId("zoom-minus"));

    // Then
    expect(screen.getByTestId("zoom-value").textContent).toBe("50%");
  });

  it("Given the page When plus is clicked twelve times Then the zoom stops at 200%", () => {
    // Given
    mount(withTickets());

    // When
    for (let i = 0; i < 12; i++) fireEvent.click(screen.getByTestId("zoom-plus"));

    // Then
    expect(screen.getByTestId("zoom-value").textContent).toBe("200%");
  });

  it("Given the page zoomed out to 70% When the zoom value is clicked Then the zoom resets to 100%", () => {
    // Given
    mount(withTickets());
    for (let i = 0; i < 3; i++) fireEvent.click(screen.getByTestId("zoom-minus"));

    // When
    fireEvent.click(screen.getByTestId("zoom-value"));

    // Then
    expect(screen.getByTestId("zoom-value").textContent).toBe("100%");
  });

  it("Given one open ticket at a station When its card is clicked Then the panel count reads 1 work item", () => {
    // Given
    mount(withTickets(at("spec", 1, "idle")));

    // When
    fireEvent.click(station("spec"));

    // Then
    expect(document.querySelector(".panel-count")!.textContent).toBe("1 work item");
  });

  it("Given an open panel When the zoom control is read Then it is shifted aside for the panel", () => {
    // Given
    mount(withTickets());

    // When
    fireEvent.click(station("spec"));

    // Then
    expect(screen.getByTestId("zoom").classList.contains("with-panel")).toBe(true);
  });

  describe("Fit", () => {
    const widthOf = (value: number) =>
      vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(value);
    afterEach(() => vi.restoreAllMocks());

    it("Given a wide page zoomed to 130% When Fit is clicked Then the zoom is 100%", () => {
      // Given
      widthOf(5000);
      mount(withTickets());
      for (let i = 0; i < 3; i++) fireEvent.click(screen.getByTestId("zoom-plus"));

      // When
      fireEvent.click(screen.getByTestId("zoom-fit"));

      // Then
      expect(screen.getByTestId("zoom-value").textContent).toBe("100%");
    });

    it("Given a narrow page When Fit is clicked Then the map shrinks below 100% and not under 50%", () => {
      // Given
      widthOf(700);
      mount(withTickets());

      // When
      fireEvent.click(screen.getByTestId("zoom-fit"));

      // Then
      const percent = parseInt(screen.getByTestId("zoom-value").textContent!, 10);
      expect(percent).toBeLessThan(100);
      expect(percent).toBeGreaterThanOrEqual(50);
    });
  });
});
