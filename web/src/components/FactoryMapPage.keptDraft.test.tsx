import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { writeKeptDraft } from "../lib/draftStore";
import { editServer, FULL_FILES, mountEdit, setupMap, typePrompt } from "./FactoryMapPage.testkit";

setupMap();

const reopen = async (server = editServer()) => {
  cleanup();
  await mountEdit(server);
  return server;
};

const keep = (base = FULL_FILES) => {
  const draft = FULL_FILES.map((f) => (f.name === "triage" ? { ...f, prompt: "Kept.\n", raw: f.raw.replace("Sort the issue.\n", "Kept.\n") } : f));
  writeKeptDraft("full", { version: 1, base: { stations: base }, draft: { stations: draft }, positions: {} });
};

describe("Kept draft", () => {
  it("Given Triage's prompt edited When the page is opened again Then the draft is back", async () => {
    // Given Triage's prompt edited
    await mountEdit(editServer());
    typePrompt("triage", "Sort it.\n");

    // When opening the page again
    await reopen();

    // Then the change is still there
    fireEvent.click(screen.getByTestId("station-triage"));
    expect([screen.getByTestId("fe-changes").textContent, screen.getByTestId("fe-prompt").textContent]).toEqual(["1 station changed", "Sort it."]);
  });

  it("Given a draft kept from files whose raw text has changed since When edit mode opens Then the draft is dropped with a note", async () => {
    // Given a draft kept from an older Triage text
    keep(FULL_FILES.map((f) => (f.name === "triage" ? { ...f, raw: f.raw.replace("next: build", "next: review") } : f)));

    // When opening edit mode
    await mountEdit(editServer());

    // Then the note shows and the files are as on disk
    expect([screen.getByTestId("fe-draft-dropped").textContent, screen.getByTestId("fe-changes").textContent]).toEqual([
      "Your unsaved draft was dropped because the definition changed.Dismiss",
      "0 stations changed",
    ]);
  });

  it("Given the dropped-draft note When Dismiss is clicked Then it goes away", async () => {
    // Given a dropped draft's note
    keep(FULL_FILES.map((f) => (f.name === "triage" ? { ...f, raw: `${f.raw}More.\n` } : f)));
    await mountEdit(editServer());

    // When dismissing it
    fireEvent.click(screen.getByTestId("fe-draft-dropped-dismiss"));

    // Then
    expect(screen.queryByTestId("fe-draft-dropped")).toBeNull();
  });

  it("Given a dropped draft When the page is opened again Then no note shows, for nothing was kept", async () => {
    // Given a draft dropped on opening
    keep(FULL_FILES.map((f) => (f.name === "triage" ? { ...f, raw: `${f.raw}More.\n` } : f)));
    await mountEdit(editServer());

    // When opening again
    await reopen();

    // Then
    expect(screen.queryByTestId("fe-draft-dropped")).toBeNull();
  });

  it("Given a draft kept from the files on disk When edit mode opens Then it is checked at once, without waiting for a pause", async () => {
    // Given a kept draft of the files as they are
    keep();
    const server = editServer();

    // When opening edit mode
    await mountEdit(server);

    // Then a dry run of the kept change went out
    await waitFor(() => expect(server.sent.map((e) => [e.dryRun, e.changes.map((c) => c.path)])).toEqual([[true, ["factories/full/stations/triage.md"]]]));
  });

  it("Given a kept draft When it is discarded and the page opened again Then nothing is changed", async () => {
    // Given a kept draft
    keep();
    await mountEdit(editServer());

    // When discarding it and opening again
    fireEvent.click(screen.getByTestId("fe-discard"));
    fireEvent.click(screen.getByTestId("fe-discard-confirm"));
    await reopen();

    // Then
    expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed");
  });
});
