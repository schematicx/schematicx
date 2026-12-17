import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { editServer, mountApp, mountEdit, setupMap, station, typePrompt } from "./FactoryMapPage.testkit";

setupMap();

describe("Edit mode", () => {
  it("Given Full's map When Edit factory is clicked Then the map is in edit mode with the breadcrumb Full › Editing and nothing changed", async () => {
    // Given Full's map
    const server = editServer();
    mountApp("#overview/factory=full", server.routes);
    const edit = await screen.findByTestId("edit-floor");

    // When following Edit factory
    window.location.hash = edit.getAttribute("href")!;
    window.dispatchEvent(new HashChangeEvent("hashchange"));

    // Then edit mode shows, with no change and Save disabled
    await screen.findByTestId("fe-changes");
    expect([screen.getByTestId("page-bar").textContent, screen.getByTestId("fe-changes").textContent, (screen.getByTestId("fe-save") as HTMLButtonElement).disabled]).toEqual([
      "Full›Editing",
      "0 stations changed",
      true,
    ]);
  });

  it("Given Triage's panel on the map When Edit this station is followed Then edit mode opens with Triage's prompt", async () => {
    // Given Triage's panel on Full's map
    const server = editServer();
    mountApp("#overview/factory=full/station=triage", server.routes);
    const edit = await screen.findByTestId("station-panel-edit");

    // When following Edit this station
    window.location.hash = edit.getAttribute("href")!;
    window.dispatchEvent(new HashChangeEvent("hashchange"));

    // Then Triage's edit panel shows its prompt
    expect((await screen.findByTestId("fe-prompt")).textContent).toBe("Sort the issue.");
  });

  it("Given edit mode When Triage's prompt is edited Then one station is changed, Save is enabled and the hash names the prompt", async () => {
    // Given edit mode on Full
    await mountEdit(editServer());

    // When editing Triage's prompt
    typePrompt("triage", "Sort it.\n");

    // Then
    expect([screen.getByTestId("fe-changes").textContent, (screen.getByTestId("fe-save") as HTMLButtonElement).disabled, window.location.hash]).toEqual([
      "1 station changed",
      false,
      "#overview/factory=full/edit/station=triage/prompt=edit",
    ]);
  });

  it("Given edit mode When Triage's Raw text gets a new next Then the map draws Triage's line to Review", async () => {
    // Given edit mode with Triage's Raw tab
    await mountEdit(editServer(), "#overview/factory=full/edit/station=triage/tab=raw");
    const raw = screen.getByTestId("fe-raw") as HTMLTextAreaElement;

    // When pointing Triage's next at Review in its text
    fireEvent.change(raw, { target: { value: raw.value.replace("next: build", "next: review") } });

    // Then the map's line from Triage leads to Review
    const lines = [...document.querySelectorAll("[data-edge^='triage>']")].map((e) => e.getAttribute("data-edge"));
    expect(lines).toEqual(["triage>review"]);
  });

  it("Given a changed prompt When Discard is confirmed Then nothing is changed and the prompt is back", async () => {
    // Given Triage's prompt edited
    await mountEdit(editServer());
    typePrompt("triage", "Sort it.\n");

    // When discarding and confirming
    fireEvent.click(screen.getByTestId("fe-discard"));
    fireEvent.click(screen.getByTestId("fe-discard-confirm"));

    // Then
    expect([screen.getByTestId("fe-changes").textContent, (screen.getByTestId("fe-prompt-text") as HTMLTextAreaElement).value]).toEqual([
      "0 stations changed",
      "Sort the issue.\n",
    ]);
  });

  it("Given a changed prompt When Discard is asked and Keep editing chosen Then the change stays", async () => {
    // Given Triage's prompt edited
    await mountEdit(editServer());
    typePrompt("triage", "Sort it.\n");

    // When asking to discard and keeping on
    fireEvent.click(screen.getByTestId("fe-discard"));
    fireEvent.click(screen.getByTestId("fe-discard-cancel"));

    // Then
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given nothing changed When looking at Discard Then it is disabled", async () => {
    // Given edit mode with no change
    await mountEdit(editServer());

    // When looking at Discard
    const discard = screen.getByTestId("fe-discard") as HTMLButtonElement;

    // Then it cannot be pressed
    expect(discard.disabled).toBe(true);
  });

  it("Given edit mode When Done editing is clicked Then the live map shows again and the hash leaves edit mode", async () => {
    // Given edit mode on Full
    await mountEdit(editServer());

    // When clicking Done editing
    fireEvent.click(screen.getByTestId("fe-done"));

    // Then the map with Edit factory is back
    expect([screen.queryByTestId("edit-floor") !== null, screen.queryByTestId("fe-changes"), window.location.hash]).toEqual([true, null, "#overview/factory=full"]);
  });

  it("Given edit mode When + Add is clicked Then new-station is a changed station, on the map and open", async () => {
    // Given edit mode on Full
    await mountEdit(editServer());

    // When adding a station
    fireEvent.click(screen.getByTestId("fe-add"));

    // Then
    expect([station("new-station").textContent, screen.getByTestId("fe-path").textContent, screen.getByTestId("fe-changes").textContent]).toEqual([
      "◆New station",
      "factories/full/stations/new-station.md",
      "1 station changed",
    ]);
  });

  it("Given Implement's panel in edit mode When Delete station is clicked Then Implement leaves the map and counts as changed", async () => {
    // Given Implement's panel in edit mode
    await mountEdit(editServer(), "#overview/factory=full/edit/station=implement");

    // When deleting it
    fireEvent.click(screen.getByTestId("fe-delete"));

    // Then
    expect([screen.queryByTestId("station-implement"), screen.queryByTestId("station-panel"), screen.getByTestId("fe-changes").textContent]).toEqual([
      null,
      null,
      "1 station changed",
    ]);
  });
});
