import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi, type Mock } from "vitest";
import { CORE_LAYOUT } from "../fixtures/oldFloors";
import { stationMap } from "../lib/stationMap";
import { updatePrompt } from "../lib/draftMap";
import type { StationFiles } from "../issueTypes";
import { FactoryOverviewPage } from "./FactoryOverviewPage";
import { apiOf, files, mountEditable, nothingStored, respond, setupEditable, setupOverview, station, worldSnapshot } from "./FactoryOverviewPage.testkit";

setupOverview();

describe("Factory overview edit mode", () => {
  const filesRequests = (fetcher: typeof fetch) =>
    (fetcher as unknown as Mock).mock.calls.filter(([url]) => !String(url).endsWith("/layout"));

  setupEditable();

  it("Given the normal map When Edit floor is clicked Then the breadcrumb ends in › Editing with no Esc hint and Done editing shown", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    expect(screen.getByTestId("edit-floor").textContent).toBe("✎ Edit floor");

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Core floor›Editing");
    expect(screen.getByTestId("crumb-page").getAttribute("aria-current")).toBe("page");
    expect(screen.queryByTestId("crumb-esc")).toBeNull();
    expect(screen.getByTestId("fe-done")).toBeTruthy();
    expect(screen.getByTestId("fe-add")).toBeTruthy();
    expect(screen.queryByTestId("edit-floor")).toBeNull();
  });

  it("Given a floor name holding a bidi override When rendered Then crumb-floor shows the name without it", () => {
    // Given
    const name = "Co‮re";

    // When
    render(<FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey="core" factoryName={name} api={nothingStored} />);

    // Then
    expect(screen.getByTestId("crumb-floor").textContent).toBe("Co re floor");
  });

  it("Given edit mode When the floor crumb is clicked Then edit mode is left and the normal map shows", () => {
    // Given
    window.location.hash = "#overview/factory=core";
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.click(screen.getByTestId("crumb-floor"));

    // Then
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Core floor");
    expect(screen.getByTestId("edit-floor")).toBeTruthy();
    expect(screen.queryByTestId("fe-done")).toBeNull();
    expect(window.location.hash).toBe("#overview/factory=core");
  });

  it("Given edit mode When the Overview crumb is clicked Then edit mode is left and the building is asked for", () => {
    // Given
    const onBuilding = vi.fn();
    render(
      <FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey="core" factoryName="Core" api={apiOf(vi.fn(() => respond(files())) as unknown as typeof fetch)} onBuilding={onBuilding} />,
    );
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.click(screen.getByTestId("crumb-overview"));

    // Then
    expect(onBuilding).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId("fe-done")).toBeNull();
  });

  it("Given edit mode When Done editing is clicked Then the normal map shows again", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.click(screen.getByTestId("fe-done"));

    // Then
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Core floor");
    expect(screen.getByTestId("edit-floor")).toBeTruthy();
    expect(screen.queryByTestId("fe-done")).toBeNull();
  });

  const mountWithSavedLayout = (deleteStatus = 200) => {
    const fetcher = vi.fn((url: string, init?: RequestInit) => {
      if (init?.method === "DELETE") return Promise.resolve(new Response("{}", { status: deleteStatus }));
      return url.endsWith("/layout") ? respond(CORE_LAYOUT) : respond(files());
    }) as unknown as typeof fetch;
    render(<FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey="core" factoryName="Core" api={apiOf(fetcher)} />);
    return fetcher;
  };
  const deletes = (fetcher: typeof fetch) =>
    (fetcher as unknown as Mock).mock.calls.filter(([, init]) => (init as RequestInit | undefined)?.method === "DELETE");

  it("Given edit mode When the toolbar is read Then Reset layout and the map hint are shown", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    expect(screen.getByTestId("fe-reset-layout").textContent).toBe("Reset layout");
    expect(screen.getByTestId("fe-tip").textContent).toBe("Click a station to edit it, or a line to shape it. Drag stations to move them.");
  });

  it("Given edit mode When a station is selected Then the hint explains connecting and deleting", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.click(station("review"));

    // Then
    expect(screen.getByTestId("fe-tip").textContent).toBe("Add lines with “+ connect to…” in the panel. Delete removes the station.");
  });

  it("Given edit mode When the map is read Then it has fe-map and a fe-line per drawn line", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    expect(screen.getByTestId("fe-map")).toBeTruthy();
    expect(screen.getByTestId("fe-line-merge-build")).toBeTruthy();
    const drawn = [...document.querySelectorAll("svg.edges path[data-edge]")].map((p) => `fe-line-${p.getAttribute("data-edge")!.replace(">", "-")}`);
    expect(drawn.length).toBeGreaterThan(0);
    expect(drawn.every((id) => screen.queryByTestId(id) !== null)).toBe(true);
  });

  it("Given no saved layout When edit mode is entered Then Reset layout is disabled", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    expect((screen.getByTestId("fe-reset-layout") as HTMLButtonElement).disabled).toBe(true);
  });

  const edgeStroke = (edge: string) => document.querySelector(`svg.edges path[data-edge='${edge}']`)!.getAttribute("stroke");
  const resetLine = () => screen.queryByTestId("fe-reset-line") as HTMLButtonElement | null;
  const editWithLineSelected = () => {
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));
    fireEvent.click(screen.getByTestId("fe-line-merge-build"));
  };

  it("Given edit mode When a line is clicked Then it is drawn blue with its handles and Reset line shows", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.click(screen.getByTestId("fe-line-merge-build"));

    // Then
    expect(edgeStroke("merge>build")).toBe("var(--select-line)");
    expect(screen.getByTestId("fe-line-handle-a0")).toBeTruthy();
    expect(screen.getByTestId("fe-line-handle-a1")).toBeTruthy();
    expect(resetLine()).not.toBeNull();
  });

  it("Given edit mode When a line's outcome label is clicked Then that line is selected", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.click(screen.getByTestId("edge-label-conflict"));

    // Then
    expect(edgeStroke("merge>build")).toBe("var(--select-line)");
    expect(resetLine()).not.toBeNull();
  });

  it("Given edit mode When a line is clicked Then the hint explains dragging its parts and ends", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.click(screen.getByTestId("fe-line-merge-build"));

    // Then
    expect(screen.getByTestId("fe-tip").textContent).toBe(
      "Drag the line’s parts to move them · drag the blue ends along the station’s edge (snaps to the middle of each side)",
    );
  });

  it("Given a selected line When the map background is pressed Then no line is selected", () => {
    // Given
    editWithLineSelected();

    // When
    fireEvent.mouseDown(screen.getByTestId("canvas"));

    // Then
    expect(resetLine()).toBeNull();
    expect(edgeStroke("merge>build")).toBe("var(--done-fill)");
  });

  it("Given a selected line When a station is clicked Then no line is selected", () => {
    // Given
    editWithLineSelected();

    // When
    fireEvent.click(station("review"));

    // Then
    expect(resetLine()).toBeNull();
    expect(edgeStroke("merge>build")).toBe("var(--done-fill)");
  });

  it("Given a selected line with no saved entry When the toolbar is read Then Reset line is disabled", () => {
    // Given
    editWithLineSelected();

    // When
    const button = resetLine();

    // Then
    expect(button!.disabled).toBe(true);
  });

  it("Given a saved shape for the selected line When the toolbar is read Then Reset line is enabled", async () => {
    // Given
    mountWithSavedLayout();
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.click(screen.getByTestId("fe-line-merge-build"));

    // Then
    await waitFor(() => expect(resetLine()!.disabled).toBe(false));
  });

  it("Given the normal map When a line's outcome label is clicked Then no line is selected", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // When
    fireEvent.click(screen.getByTestId("edge-label-conflict"));

    // Then
    expect(resetLine()).toBeNull();
    expect(edgeStroke("merge>build")).toBe("var(--done-fill)");
  });

  it("Given a saved layout When Reset layout is clicked in edit mode Then the button is disabled again", async () => {
    // Given
    mountWithSavedLayout();
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect((screen.getByTestId("fe-reset-layout") as HTMLButtonElement).disabled).toBe(false));

    // When
    fireEvent.click(screen.getByTestId("fe-reset-layout"));

    // Then
    await waitFor(() => expect((screen.getByTestId("fe-reset-layout") as HTMLButtonElement).disabled).toBe(true));
  });

  it("Given a saved layout When Reset layout is clicked Then a DELETE goes to the layout path", async () => {
    // Given
    const fetcher = mountWithSavedLayout();
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect((screen.getByTestId("fe-reset-layout") as HTMLButtonElement).disabled).toBe(false));

    // When
    fireEvent.click(screen.getByTestId("fe-reset-layout"));

    // Then
    await waitFor(() => expect(deletes(fetcher)).toHaveLength(1));
    expect(deletes(fetcher)[0]![0]).toBe("/api/factories/core/layout");
  });

  it("Given a saved layout When the DELETE fails Then the layout stays and an error shows", async () => {
    // Given
    mountWithSavedLayout(500);
    await waitFor(() => expect(station("fix").style.left).toBe("640px"));
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect((screen.getByTestId("fe-reset-layout") as HTMLButtonElement).disabled).toBe(false));

    // When
    fireEvent.click(screen.getByTestId("fe-reset-layout"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-reset-error")).toBeTruthy());
    expect(station("fix").style.left).toBe("640px");
    expect((screen.getByTestId("fe-reset-layout") as HTMLButtonElement).disabled).toBe(false);
  });

  it("Given a saved layout When Reset layout is clicked and editing ends Then the map uses the automatic positions", async () => {
    // Given
    mountWithSavedLayout();
    await waitFor(() => expect(station("fix").style.left).toBe("640px"));
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect((screen.getByTestId("fe-reset-layout") as HTMLButtonElement).disabled).toBe(false));

    // When
    fireEvent.click(screen.getByTestId("fe-reset-layout"));
    await waitFor(() => expect((screen.getByTestId("fe-reset-layout") as HTMLButtonElement).disabled).toBe(true));
    fireEvent.click(screen.getByTestId("fe-done"));

    // Then
    const plain = stationMap(worldSnapshot(["overview"]).stations, worldSnapshot(["overview"]).edges, worldSnapshot(["overview"]).final);
    expect(station("fix").style.left).toBe(`${plain.cards.find((c) => c.name === "fix")!.x}px`);
  });

  it("Given the normal map When it is read Then the edit toolbar extras and edit-only test ids are absent", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // When
    const ids = ["fe-reset-layout", "fe-tip", "fe-line-merge-build"].map((id) => screen.queryByTestId(id));

    // Then
    expect(ids).toEqual([null, null, null]);
  });

  it("Given the normal map When it is read Then fe-map is on the map element", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // When
    const map = screen.getByTestId("fe-map");

    // Then
    expect(map.contains(station("review"))).toBe(true);
  });

  it("Given an untouched draft When edit mode is entered Then the changes count reads 0 stations changed", async () => {
    // Given
    const fetcher = vi.fn(() => respond(files())) as unknown as typeof fetch;
    mountEditable(fetcher);

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    await waitFor(() => expect(filesRequests(fetcher)).toHaveLength(1));
    expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed");
  });

  it("Given the hash /edit/draft=add When the files load Then the added station is on the map and 1 station changed shows", async () => {
    // Given
    window.location.hash = "#overview/factory=core/edit/draft=add";

    // When
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed"));
    expect(screen.getByTestId("station-station-1")).toBeTruthy();
  });

  it("Given the hash /edit/draft=add When the files load Then the problems button counts the added station's missing next and its card has a red badge", async () => {
    // Given
    window.location.hash = "#overview/factory=core/edit/draft=add";

    // When
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-problems").textContent).toBe("3 errors ⌄"));
    expect(screen.getByTestId("fe-badge-station-1").className).toContain("error");
    expect(screen.getByTestId("station-station-1").className).toContain("bad");
  });

  it("Given review pass is retargeted away from merge When merge loses its only route Then merge is flagged unreachable, and clears once pass points back", async () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));
    fireEvent.click(await screen.findByTestId("station-review"));
    await screen.findByTestId("fe-properties");

    // When
    fireEvent.change(screen.getByTestId("fe-next-pass"), { target: { value: "build" } });

    // Then
    expect(screen.getByTestId("fe-problems").textContent).toBe("2 errors ⌄");
    expect(screen.getByTestId("fe-badge-merge").className).toContain("error");
    fireEvent.click(screen.getByTestId("fe-problems"));
    expect(screen.getByTestId("fe-problem-0").textContent).toContain("unreachable");
    expect(screen.getByTestId("fe-problem-1").textContent).toContain("unreachable");

    // When
    fireEvent.change(screen.getByTestId("fe-next-pass"), { target: { value: "merge" } });

    // Then
    expect(screen.queryByTestId("fe-problems")).toBeNull();
    expect(screen.queryByTestId("fe-badge-merge")).toBeNull();
  });

  it("Given a prompt naming an outcome its station lacks When edit mode loads Then the problems button counts a warning and the card has an amber badge", async () => {
    // Given
    const draft = updatePrompt(files(), "review", "Finish with outcome `approved`.\n");
    mountEditable(vi.fn(() => respond(draft)) as unknown as typeof fetch);

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-problems").textContent).toBe("1 warning ⌄"));
    expect(screen.getByTestId("fe-badge-review").className).toContain("warn");
  });

  it("Given a draft with no problems When edit mode has loaded Then there is no problems button", async () => {
    // Given
    const fetcher = vi.fn(() => respond(files())) as unknown as typeof fetch;
    mountEditable(fetcher);

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    await waitFor(() => expect((screen.getByTestId("fe-add") as HTMLButtonElement).disabled).toBe(false));
    expect(screen.queryByTestId("fe-problems")).toBeNull();
  });

  it("Given the problems menu is open When a problem row is clicked Then that station is selected and the menu closes", async () => {
    // Given
    window.location.hash = "#overview/factory=core/edit/draft=add";
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(await screen.findByTestId("fe-problems"));

    // When
    fireEvent.click(screen.getByTestId("fe-problem-0"));

    // Then
    expect(screen.getByTestId("fe-path").textContent).toBe("factories/core/stations/station-1.md");
    expect(screen.getByTestId("fe-msg-next").textContent).toBe("Needs next: a station, or outcomes");
    expect(screen.queryByTestId("fe-problems-menu")).toBeNull();
  });

  it("Given the hash /edit without draft=add When the files load Then no station is added and 0 stations changed shows", async () => {
    // Given
    window.location.hash = "#overview/factory=core/edit";
    const fetcher = vi.fn(() => respond(files())) as unknown as typeof fetch;

    // When
    mountEditable(fetcher);

    // Then
    await waitFor(() => expect(filesRequests(fetcher)).toHaveLength(1));
    expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed");
    expect(screen.queryByTestId("station-station-1")).toBeNull();
  });

  it("Given station files that fail to load with a plain string When Edit floor is clicked Then fe-error shows that string", async () => {
    // Given
    const fetcher = vi.fn((url: string) =>
      url.endsWith("/layout") ? respond(CORE_LAYOUT) : Promise.reject("files unavailable"),
    ) as unknown as typeof fetch;
    mountEditable(fetcher);

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-error").textContent).toBe("files unavailable"));
  });

  it("Given station files that answer 500 When Edit floor is clicked Then fe-error shows the load error's message", async () => {
    // Given
    const fetcher = vi.fn((url: string) =>
      url.endsWith("/layout") ? respond(CORE_LAYOUT) : Promise.resolve(new Response("", { status: 500 })),
    ) as unknown as typeof fetch;
    mountEditable(fetcher);

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-error").textContent).toBe("stations of factory 'core' failed to load: 500"));
  });

  it("Given station files still loading When + Add is clicked Then no station is added", () => {
    // Given
    const fetcher = vi.fn((url: string) => (url.endsWith("/layout") ? respond(CORE_LAYOUT) : new Promise<Response>(() => {}))) as unknown as typeof fetch;
    mountEditable(fetcher);
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.click(screen.getByTestId("fe-add"));

    // Then
    expect(screen.queryByTestId("station-station-1")).toBeNull();
    expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed");
  });

  it.each(["Enter", " "])("Given edit mode When %j is pressed on a line's outcome label Then that line is selected", (key) => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.keyDown(screen.getByTestId("edge-label-conflict"), { key });

    // Then
    expect(edgeStroke("merge>build")).toBe("var(--select-line)");
    expect(resetLine()).not.toBeNull();
  });

  it("Given edit mode When another key is pressed on a line's outcome label Then no line is selected", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));

    // When
    fireEvent.keyDown(screen.getByTestId("edge-label-conflict"), { key: "a" });

    // Then
    expect(edgeStroke("merge>build")).toBe("var(--done-fill)");
    expect(resetLine()).toBeNull();
  });

  it("Given the route #overview/factory=minimal/edit When core's page mounts Then core shows its normal map", () => {
    // Given
    window.location.hash = "#overview/factory=minimal/edit";

    // When
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // Then
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Core floor");
    expect(screen.getByTestId("edit-floor")).toBeTruthy();
  });

  it("Given a draft kept after Done editing and the live files changed since When edit mode is entered again Then the first draft is still there", async () => {
    // Given
    const first = files();
    const second: StationFiles = { ...first, stations: first.stations.map((s, i) => (i === 0 ? { ...s, raw: `${s.raw}changed upstream\n` } : s)) };
    let filesCalls = 0;
    const fetcher = vi.fn((url: string) => (url.endsWith("/layout") ? respond(CORE_LAYOUT) : respond(filesCalls++ === 0 ? first : second))) as unknown as typeof fetch;
    mountEditable(fetcher);
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect(filesRequests(fetcher)).toHaveLength(1));
    fireEvent.click(screen.getByTestId("fe-done"));

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed"));
  });

  it("Given the route #overview/factory=core/edit/station=build When the page mounts Then edit mode shows with the station selected", () => {
    // Given
    window.location.hash = "#overview/factory=core/edit/station=build";

    // When
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // Then
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Core floor›Editing");
    expect(screen.getByTestId("station-build").classList.contains("on")).toBe(true);
    expect(screen.getByTestId("station-panel")).toBeTruthy();
  });

  it("Given the minimal floor in edit mode When the address changes to #overview/factory=core/edit Then core opens in edit mode", () => {
    // Given
    window.location.hash = "#overview/factory=minimal/edit";
    const fetcher = vi.fn(() => respond(files())) as unknown as typeof fetch;
    const page = (key: string, name: string) => (
      <FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey={key} factoryName={name} api={apiOf(fetcher)} />
    );
    const { rerender } = render(page("minimal", "Minimal"));

    // When
    window.location.hash = "#overview/factory=core/edit";
    rerender(page("core", "Core"));

    // Then
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Core floor›Editing");
  });

  it("Given the core floor in edit mode When the address changes to #overview/factory=minimal Then minimal opens in view mode", () => {
    // Given
    window.location.hash = "#overview/factory=core/edit";
    const fetcher = vi.fn(() => respond(files())) as unknown as typeof fetch;
    const page = (key: string, name: string) => (
      <FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey={key} factoryName={name} api={apiOf(fetcher)} />
    );
    const { rerender } = render(page("core", "Core"));

    // When
    window.location.hash = "#overview/factory=minimal";
    rerender(page("minimal", "Minimal"));

    // Then
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Minimal floor");
  });
});
