import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { editServer, FULL_FILES, mountApp, mountEdit, setupMap, station, typePrompt } from "./FactoryMapPage.testkit";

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

  it("Given the editor opened from the old floor page's Edit floor When an edited prompt is saved Then the saved note shows", async () => {
    // Given the editor, opened by following Edit floor on Full's old floor page
    const server = editServer();
    mountApp("#overview/factory=full", server.routes);
    const edit = await screen.findByTestId("edit-floor");
    window.location.hash = edit.getAttribute("href")!;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
    await screen.findByTestId("fe-changes");
    await screen.findByTestId("station-triage");
    typePrompt("triage", "Sort it.\n");

    // When saving
    fireEvent.click(screen.getByTestId("fe-save"));

    // Then
    expect(await screen.findByTestId("fe-saved")).toBeTruthy();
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

  it("Given edit mode When + Add is clicked twice Then station-1 and station-2 are on the map, the second open, and 2 stations changed", async () => {
    // Given edit mode on Full
    await mountEdit(editServer());

    // When adding two stations
    fireEvent.click(screen.getByTestId("fe-add"));
    fireEvent.click(screen.getByTestId("fe-add"));

    // Then
    expect([station("station-1").textContent, station("station-2").textContent, screen.getByTestId("fe-path").textContent, screen.getByTestId("fe-changes").textContent]).toEqual([
      "◆Station 1",
      "◆Station 2",
      "factories/full/stations/station-2.md",
      "2 stations changed",
    ]);
  });

  it("Given two stations added When Save is clicked Then both are posted as changes under the factory's stations", async () => {
    // Given two stations added
    const server = editServer();
    await mountEdit(server);
    fireEvent.click(screen.getByTestId("fe-add"));
    fireEvent.click(screen.getByTestId("fe-add"));

    // When saving
    fireEvent.click(screen.getByTestId("fe-save"));

    // Then
    await waitFor(() =>
      expect(server.sent.filter((e) => !e.dryRun)).toEqual([
        {
          changes: [
            { path: "factories/full/stations/station-1.md", content: "---\nnext: end\n---\n" },
            { path: "factories/full/stations/station-2.md", content: "---\nnext: end\n---\n" },
          ],
          deletes: [],
          dryRun: false,
        },
      ]),
    );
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

  it("Given Review's panel, Build's next When Review is deleted Then Build has the unknown-target problem and Save is disabled", async () => {
    // Given Review's panel in edit mode; Build's next is Review
    await mountEdit(editServer(), "#overview/factory=full/edit/station=review");

    // When deleting Review
    fireEvent.click(screen.getByTestId("fe-delete"));
    fireEvent.click(screen.getByTestId("fe-problems"));

    // Then
    expect([screen.getByTestId("fe-problems-menu").textContent, (screen.getByTestId("fe-save") as HTMLButtonElement).disabled]).toEqual([
      expect.stringContaining("buildnext: no station review in factory full"),
      true,
    ]);
  });

  it("Given a station no other station leads to When it is deleted and saved Then its path is posted under deletes", async () => {
    // Given Full with a station Spare that nothing leads to, its panel open
    const spare = { name: "spare", path: "factories/full/stations/spare.md", frontMatter: { next: "end" }, prompt: "", raw: "---\nnext: end\n---\n" };
    const server = editServer({ files: [...FULL_FILES, spare] });
    await mountEdit(server, "#overview/factory=full/edit/station=spare");

    // When deleting it and saving
    fireEvent.click(screen.getByTestId("fe-delete"));
    fireEvent.click(screen.getByTestId("fe-save"));

    // Then
    await waitFor(() => expect(server.sent.filter((e) => !e.dryRun)).toEqual([{ changes: [], deletes: ["factories/full/stations/spare.md"], dryRun: false }]));
  });
});
