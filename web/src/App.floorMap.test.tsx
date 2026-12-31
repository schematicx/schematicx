import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { App } from "./App";
import { fakeApi, goSampleApi } from "./fixtures/fakeApi";
import { parseRoute } from "./router";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

// The old world's floors, as the demo page's states open them.
function renderOldWorld(hash: string) {
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash), ["overview"], { overviewWorld: "old" })} />);
}

describe("a floor's map in the app", () => {
  it("Given #overview/factory=core on the old world's overview scene When the app opens Then the old page's cards show the stream's work items at their stations", async () => {
    // Given
    const hash = "#overview/factory=core";

    // When
    renderOldWorld(hash);

    // Then
    const spec = await screen.findByTestId("station-spec");
    await waitFor(() => expect(within(spec).getByTestId("chip-C-42").textContent).toBe("C-42"));
    expect([
      screen.getByTestId("live-pill").textContent,
      within(screen.getByTestId("station-review")).getByTestId("chip-C-118").textContent,
      screen.getByTestId("breadcrumb").textContent,
    ]).toEqual(["Live · 5 open", "C-118", "Factory Overview›core floor"]);
  });

  it("Given the held scene's work items at core's Triage When the app opens core's floor Then their chips show held", async () => {
    // Given
    const hash = "#overview/factory=core";
    window.location.hash = hash;

    // When
    render(<App api={fakeApi(parseRoute(hash), ["overview", "held"], { overviewWorld: "old" })} />);

    // Then
    const triage = await screen.findByTestId("station-triage");
    await waitFor(() => expect(within(triage).getByTestId("chip-C-61")).toBeTruthy());
    const dotOf = (id: string) => within(triage).getByTestId(`chip-${id}`).querySelector("i")?.className;
    expect([dotOf("C-61"), dotOf("C-62")]).toEqual(["held", "held"]);
  });

  it("Given no held work items on core When the app opens core's floor Then no chip shows held", async () => {
    // Given
    const hash = "#overview/factory=core";

    // When
    renderOldWorld(hash);

    // Then
    await screen.findByTestId("chip-C-135");
    expect(document.querySelectorAll("[data-testid^='chip-'] i.held")).toHaveLength(0);
  });

  it("Given an unknown factory key When the app opens its floor Then no map shows and the page says No such factory", async () => {
    // Given
    const hash = "#overview/factory=nope";
    window.location.hash = hash;

    // When
    render(<App api={goSampleApi(parseRoute(hash))} />);

    // Then
    expect((await screen.findByTestId("factory-not-found")).textContent).toContain("No such factory");
    expect(screen.queryByTestId("fe-map")).toBeNull();
  });

  it("Given core's floor When a chip is clicked Then the work item opens with a way back to the floor", async () => {
    // Given
    renderOldWorld("#overview/factory=core");
    const chip = await screen.findByTestId("chip-C-42");

    // When
    fireEvent.click(chip);

    // Then
    expect(window.location.hash).toBe("#work-item/C-42/back=floor");
  });

  it("Given core's floor When the Factory Overview crumb is clicked Then the building's hash is written", async () => {
    // Given
    renderOldWorld("#overview/factory=core");
    const crumb = await screen.findByTestId("crumb-overview");

    // When
    fireEvent.click(crumb);

    // Then
    expect(window.location.hash).toBe("#overview");
  });
  it("Given #overview/factory=core/station=review When the app opens Then Review's panel shows its title and its work items", async () => {
    // Given
    const hash = "#overview/factory=core/station=review";

    // When
    renderOldWorld(hash);

    // Then
    const panel = await screen.findByTestId("station-panel");
    await waitFor(() => expect(within(panel).getByTestId("station-panel-row-C-118").textContent).toContain("C-118"));
    expect(panel.querySelector(".panel-name")?.textContent).toBe("Review");
  });

  it("Given #overview/factory=core/station=nosuch When the app opens Then no panel opens and the map still renders", async () => {
    // Given
    const hash = "#overview/factory=core/station=nosuch";

    // When
    renderOldWorld(hash);

    // Then
    await screen.findByTestId("station-review");
    expect(screen.queryByTestId("station-panel")).toBeNull();
    expect(screen.getByTestId("fe-map")).toBeTruthy();
  });

  it("Given core's floor When Review's card is clicked Then its panel's hash is written", async () => {
    // Given
    renderOldWorld("#overview/factory=core");
    const review = await screen.findByTestId("station-review");

    // When
    fireEvent.click(review);

    // Then
    expect(window.location.hash).toBe("#overview/factory=core/station=review");
  });

  it("Given core's floor When Enter is pressed on Review's button Then its panel's hash is written", async () => {
    // Given
    renderOldWorld("#overview/factory=core");
    const review = await screen.findByTestId("station-review");
    const button = within(review).getByRole("button", { name: /Review/ });

    // When
    fireEvent.keyDown(button, { key: "Enter" });

    // Then
    expect(window.location.hash).toBe("#overview/factory=core/station=review");
  });

  it("Given Review's panel open on core's floor When Escape is pressed on C-118's chip Then the panel and its hash clear", async () => {
    // Given
    renderOldWorld("#overview/factory=core/station=review");
    await screen.findByTestId("station-panel");
    const chip = await within(screen.getByTestId("station-review")).findByTestId("chip-C-118");

    // When
    chip.focus();
    fireEvent.keyDown(chip, { key: "Escape" });

    // Then
    await waitFor(() => expect(screen.queryByTestId("station-panel")).toBeNull());
    expect(window.location.hash).toBe("#overview/factory=core");
  });

  it("Given core's floor with C-118 at Review When the map renders Then C-118's chip is a button outside Review's own button", async () => {
    // Given
    const hash = "#overview/factory=core";

    // When
    renderOldWorld(hash);

    // Then
    const review = await screen.findByTestId("station-review");
    const chip = await within(review).findByTestId("chip-C-118");
    expect([chip.tagName, chip.parentElement?.closest("button, [role='button']") ?? null]).toEqual(["BUTTON", null]);
  });
});
