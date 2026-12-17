import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { DRY_RUN_PAUSE_MS } from "../lib/dryRun";
import { readKeptDraft } from "../lib/draftStore";
import type { SaveBy } from "../types";
import { editServer, FACTORIES, FULL, mountApp, mountEdit, setupMap, typePrompt } from "./FactoryMapPage.testkit";

setupMap();

const PR = { status: 201, body: { key: "full", problems: [], pullRequest: 18, url: "https://github.com/acme/defs/pull/18" } };
const SAVED = { status: 200, body: { key: "full", problems: [] } };
const REFUSED = {
  status: 422,
  body: { key: "full", problems: [{ file: "factories/full/stations/triage.md", station: "triage", key: "starts_on", message: "repo acme/elsewhere is not served" }] },
};

const MODES: [SaveBy, string, string][] = [
  ["folder", "fe-save", "Save"],
  ["pull_request", "fe-open-pr", "Open pull request"],
];

const button = (id: string) => screen.getByTestId(id) as HTMLButtonElement;

describe.each(MODES)("Saving by %s", (saveBy, id, label) => {
  it(`Given nothing changed When edit mode opens Then ${label} is ${id} and disabled`, async () => {
    // Given the factory's files, saved by this mode
    // When opening edit mode
    await mountEdit(editServer({ saveBy }));

    // Then
    expect([button(id).textContent, button(id).disabled]).toEqual([label, true]);
  });

  it(`Given a change with a problem listed When looking at ${label} Then it is disabled`, async () => {
    // Given a dry run that finds a problem with the change
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
    await mountEdit(editServer({ saveBy, problems: () => [{ file: "factories/full/stations/merge.md", station: "merge", message: "bad" }] }));
    typePrompt("merge", "Merge.\n");

    // When the dry run answers
    await act(() => vi.advanceTimersByTimeAsync(DRY_RUN_PAUSE_MS));

    // Then
    expect([screen.getByTestId("fe-problems").textContent, button(id).disabled]).toEqual(["1 problem ⌄", true]);
  });

  it(`Given a changed prompt When ${label} is clicked Then the change is posted, not as a dry run`, async () => {
    // Given Triage's prompt changed
    const server = editServer({ saveBy, saved: saveBy === "folder" ? SAVED : PR });
    await mountEdit(server);
    typePrompt("triage", "Sort it.\n");

    // When saving
    fireEvent.click(button(id));

    // Then the edit went out to be saved
    await waitFor(() =>
      expect(server.sent.filter((e) => !e.dryRun)).toEqual([
        { changes: [{ path: "factories/full/stations/triage.md", content: "---\nstarts_on: { label: factory:ready }\nnext: build\n---\nSort it.\n" }], deletes: [], dryRun: false },
      ]),
    );
  });

  it(`Given the server answers 422 When ${label} is clicked Then edit mode and the draft stay and each problem shows`, async () => {
    // Given a server that refuses the save with a problem
    await mountEdit(editServer({ saveBy, saved: REFUSED }));
    typePrompt("triage", "Sort it.\n");

    // When saving
    fireEvent.click(button(id));

    // Then the refusal lists the problem and the change is still there
    await screen.findByTestId("fe-refusal");
    expect([
      screen.getByTestId("fe-refusal-message").textContent,
      screen.getByTestId("fe-refusal-problem-0").textContent,
      screen.getByTestId("fe-changes").textContent,
      readKeptDraft("full") !== null,
    ]).toEqual(["Not saved: schematicx check found 1 problem.", "triagestarts_on: repo acme/elsewhere is not served", "1 station changed", true]);
  });

  it(`Given the server refuses for another reason When ${label} is clicked Then its message shows and edit mode stays`, async () => {
    // Given a server that answers 409 with its reason
    await mountEdit(editServer({ saveBy, saved: { status: 409, body: { error: "the factory 'full' has an open edit pull request: #17" } } }));
    typePrompt("triage", "Sort it.\n");

    // When saving
    fireEvent.click(button(id));

    // Then
    expect((await screen.findByTestId("fe-refusal-message")).textContent).toBe("Not saved: the factory 'full' has an open edit pull request: #17");
  });
});

describe("After a save", () => {
  it("Given a pull-request factory When Open pull request succeeds Then edit mode ends and the pending note links the pull request", async () => {
    // Given a changed prompt
    await mountEdit(editServer({ saveBy: "pull_request", saved: PR }));
    typePrompt("triage", "Sort it.\n");

    // When opening the pull request
    fireEvent.click(button("fe-open-pr"));

    // Then
    const link = await screen.findByTestId("fe-pr-link");
    expect([link.getAttribute("href"), link.textContent, screen.queryByTestId("fe-changes"), readKeptDraft("full")]).toEqual([
      "https://github.com/acme/defs/pull/18",
      "#18",
      null,
      null,
    ]);
  });

  it("Given a folder factory When Save succeeds Then edit mode ends, Saved shows and the map is asked for again", async () => {
    // Given a changed prompt, and a count of the map's loads
    const server = editServer({ saveBy: "folder", saved: SAVED });
    let loads = 0;
    server.routes["GET /api/factories/full/map"] = () => {
      loads += 1;
      return { status: 200, body: FULL };
    };
    await mountEdit(server);
    typePrompt("triage", "Sort it.\n");
    const before = loads;

    // When saving
    fireEvent.click(button("fe-save"));

    // Then
    await screen.findByTestId("fe-saved");
    await waitFor(() => expect([loads > before, screen.queryByTestId("fe-changes"), readKeptDraft("full"), window.location.hash]).toEqual([true, null, null, "#overview/factory=full/station=triage"]));
  });

  it("Given the factory has an open edit pull request When its map opens Then the pending note links it", async () => {
    // Given Full with an open edit pull request
    const factories = FACTORIES.map((f) => (f.key === "full" ? { ...f, pendingEdits: [{ pullRequest: 7, url: "https://github.com/acme/defs/pull/7" }] } : f));

    // When opening Full's map
    mountApp("#overview/factory=full", { "GET /api/factories/full/map": { status: 200, body: FULL }, "GET /api/factories": { status: 200, body: factories } });

    // Then
    expect((await screen.findByTestId("fe-pr-link")).getAttribute("href")).toBe("https://github.com/acme/defs/pull/7");
  });
});
