import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { App } from "./App";
import { createSnapshotApi } from "./fixtures/workItemsStreams";
import { sentBody, strictFetch, type Answer } from "./lib/strictFetch";
import type { EditRequest, FactoryMapResponse, FactoryStationsResponse, FactoryWire } from "./types";

const BUILD_PATH = "factories/full/stations/build.md";
const BUILD_TEXT = "---\nstarts_on: { label: factory:ready }\npriority: 10\nmax_visits: 3\nnext: end\n---\nBuild it.\n";

const FULL: FactoryMapResponse = {
  key: "full",
  name: "Full",
  letter: "F",
  color: "oklch(0.66 0.08 160)",
  stations: [{ name: "build", title: "Build", kind: "agent", spawned: 0, startsOn: { label: "factory:ready" } }],
  edges: [{ from: "build", to: "end", kind: "next" }],
  workItems: [],
};

const FACTORIES: FactoryWire[] = [{ key: "full", name: "Full", letter: "F", color: "oklch(0.66 0.08 160)", stations: [{ name: "build", kind: "agent" }], pendingEdits: [] }];

const STATIONS: FactoryStationsResponse = {
  saveBy: "folder",
  broken: [],
  stations: [{ name: "build", path: BUILD_PATH, frontMatter: { starts_on: { label: "factory:ready" }, priority: 10, max_visits: 3, next: "end" }, prompt: "Build it.\n", raw: BUILD_TEXT }],
};

const NO_WORK_ITEMS: Answer = { status: 200, body: { items: [], repos: [], factoryLabel: "factory:full", triggerLabel: "ready", github: { ok: true } } };

// Full's floor in edit mode on a server that keeps each saved edit in saves.
async function editFull(saves: EditRequest[]) {
  window.location.hash = "#overview/factory=full";
  const fetcher = strictFetch({
    "GET /api/session": { status: 204 },
    "GET /api/work-items": NO_WORK_ITEMS,
    "GET /api/factories": { status: 200, body: FACTORIES },
    "GET /api/factories/full/map": { status: 200, body: FULL },
    "GET /api/factories/full/layout": { status: 200, body: { pos: {}, lines: {} } },
    "GET /api/factories/full/stations": { status: 200, body: STATIONS },
    "POST /api/factories/full/edits": (request) => {
      const edit = sentBody<EditRequest>(request);
      if (!edit.dryRun) saves.push(edit);
      return { status: 200, body: { key: "full", problems: [] } };
    },
  });
  render(<App api={createSnapshotApi(fetcher)} />);
  fireEvent.click(await screen.findByTestId("edit-floor"));
  await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-add").disabled).toBe(false));
}

afterEach(() => {
  cleanup();
  localStorage.clear();
  window.location.hash = "";
});

describe("a station's priority in the floor's editor", () => {
  it("Given a station with priority 10 whose max_visits is changed When the edit is saved Then the saved station text still has priority: 10", async () => {
    // Given
    const saves: EditRequest[] = [];
    await editFull(saves);
    fireEvent.click(screen.getByTestId("station-build"));
    fireEvent.change(await screen.findByTestId("fe-max_visits"), { target: { value: "4" } });
    await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-save").disabled).toBe(false));

    // When
    fireEvent.click(screen.getByTestId("fe-save"));

    // Then
    await screen.findByTestId("fe-saved");
    const content = saves.flatMap((s) => s.changes).find((c) => c.path === BUILD_PATH)?.content ?? "";
    expect(content.split("\n").filter((line) => /^(priority|max_visits):/.test(line))).toEqual(["priority: 10", "max_visits: 4"]);
  });
});
