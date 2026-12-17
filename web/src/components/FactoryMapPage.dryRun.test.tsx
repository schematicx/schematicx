import { act, fireEvent, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { DRY_RUN_PAUSE_MS } from "../lib/dryRun";
import type { Answer, SentRequest } from "../lib/strictFetch";
import type { EditRequest } from "../types";
import { editServer, mountEdit, setupMap, station, typePrompt } from "./FactoryMapPage.testkit";

setupMap();

const MERGE_NEXT = { file: "factories/full/stations/merge.md", station: "merge", key: "next", message: "no station buld in factory full" };
const pause = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const fakeTimers = () => vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
const dryRuns = (sent: EditRequest[]) => sent.filter((e) => e.dryRun);

describe("Dry run", () => {
  it("Given typing in a prompt When typing pauses Then one dry run checks the latest text", async () => {
    // Given edit mode
    fakeTimers();
    const server = editServer();
    await mountEdit(server);

    // When typing twice and pausing
    typePrompt("triage", "Sort");
    fireEvent.change(screen.getByTestId("fe-prompt-text"), { target: { value: "Sort it.\n" } });
    await pause(DRY_RUN_PAUSE_MS);

    // Then one dry run went out, with Triage's latest text
    expect(dryRuns(server.sent)).toEqual([
      { changes: [{ path: "factories/full/stations/triage.md", content: "---\nstarts_on: { label: factory:ready }\nnext: build\n---\nSort it.\n" }], deletes: [], dryRun: true },
    ]);
  });

  it("Given typing in a prompt When less than the pause has passed Then no dry run went out yet", async () => {
    // Given edit mode
    fakeTimers();
    const server = editServer();
    await mountEdit(server);

    // When typing and waiting less than the pause
    typePrompt("triage", "Sort it.\n");
    await pause(DRY_RUN_PAUSE_MS - 100);

    // Then nothing was checked
    expect(dryRuns(server.sent)).toEqual([]);
  });

  it("Given the dry run finds a problem at Merge When it answers Then the problems button counts it, Merge has a badge and Save is disabled", async () => {
    // Given a server whose dry run finds Merge's next wrong
    fakeTimers();
    await mountEdit(editServer({ problems: () => [MERGE_NEXT] }));

    // When editing and pausing
    typePrompt("merge", "Merge.\n");
    await pause(DRY_RUN_PAUSE_MS);

    // Then
    expect([screen.getByTestId("fe-problems").textContent, screen.getByTestId("fe-badge-merge").textContent, (screen.getByTestId("fe-save") as HTMLButtonElement).disabled]).toEqual([
      "1 problem ⌄",
      "1",
      true,
    ]);
  });

  it("Given problems are listed When the problems button is clicked Then its menu lists each with its station, key and message", async () => {
    // Given the dry run found Merge's next wrong
    fakeTimers();
    await mountEdit(editServer({ problems: () => [MERGE_NEXT] }));
    typePrompt("merge", "Merge.\n");
    await pause(DRY_RUN_PAUSE_MS);

    // When opening the problems menu
    fireEvent.click(screen.getByTestId("fe-problems"));

    // Then
    expect(screen.getByTestId("fe-problem-0").textContent).toBe("mergenext: no station buld in factory full");
  });

  it("Given an answer to an older draft comes after a newer one When both are in Then the newer draft's problems show", async () => {
    // Given a server that answers the first dry run late, with a problem, and the second at once, with none
    fakeTimers();
    let answerFirst: () => void = () => undefined;
    const server = editServer();
    const answerAtOnce = server.routes["POST /api/factories/full/edits"] as (request: SentRequest) => Answer;
    server.routes["POST /api/factories/full/edits"] = (request) => {
      if (dryRuns(server.sent).length > 0) return answerAtOnce(request);
      server.sent.push(request.body as EditRequest);
      return new Promise<Answer>((resolve) => {
        answerFirst = () => resolve({ status: 200, body: { key: "full", problems: [MERGE_NEXT] } });
      });
    };
    await mountEdit(server);
    typePrompt("merge", "Merge.\n");
    await pause(DRY_RUN_PAUSE_MS);

    // When a newer draft is checked, and then the first answer arrives
    fireEvent.change(screen.getByTestId("fe-prompt-text"), { target: { value: "Merge it.\n" } });
    await pause(DRY_RUN_PAUSE_MS);
    await act(async () => answerFirst());

    // Then no problem shows
    expect(screen.queryByTestId("fe-problems")).toBeNull();
  });

  it("Given Raw text whose front matter is never closed When it is typed Then the problem shows at once on its station", async () => {
    // Given Triage's Raw tab
    await mountEdit(editServer(), "#overview/factory=full/edit/station=triage/tab=raw");

    // When typing text without the closing fence
    fireEvent.change(screen.getByTestId("fe-raw"), { target: { value: "---\nnext: build\n" } });
    fireEvent.click(screen.getByTestId("fe-problems"));

    // Then the problem names Triage and the line
    expect([screen.getByTestId("fe-problem-0").textContent, station("triage").className.includes("bad")]).toEqual([
      "triageline 1: Front matter is not closed with ---",
      true,
    ]);
  });
});
