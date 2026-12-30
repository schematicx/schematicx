import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { Fetcher } from "../api";
import { addStation } from "../lib/draftMap";
import { writeKeptDraft } from "../lib/draftStore";
import { files, mountEditable, setupEditable, setupOverview, station } from "./FactoryOverviewPage.testkit";

setupOverview();

const EDITS = "/api/factories/core/edits";
const TORN = {
  name: "audit",
  path: "factories/core/stations/audit.md",
  raw: "---\nnext: end\nAudit the pull request.\n",
  problem: "front matter has no closing --- line",
};
const reply = (status: number, body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { status }));
const sentBody = (init?: RequestInit): { deletes: unknown; dryRun: unknown } => {
  if (typeof init?.body !== "string") throw new Error("the request has no JSON body");
  const sent: unknown = JSON.parse(init.body);
  if (typeof sent !== "object" || sent === null || !("deletes" in sent)) throw new Error("the request is not an edit");
  return { deletes: sent.deletes, dryRun: "dryRun" in sent ? sent.dryRun : undefined };
};
const tornProblem = { file: TORN.path, station: "audit", message: TORN.problem };
// Core's stations with one broken file, refused as Go's loader does while an edit leaves it in place.
const tornServer = (broken = [TORN]) =>
  vi.fn<Fetcher>((url: string, init?: RequestInit) => {
    if (url !== EDITS) return reply(200, { ...files(), broken });
    const sent = sentBody(init);
    const leftInPlace = !(Array.isArray(sent.deletes) && sent.deletes.includes(TORN.path));
    if (sent.dryRun === true) return reply(200, { key: "core", problems: leftInPlace ? [tornProblem] : [] });
    if (leftInPlace) return reply(422, { key: "core", problems: [tornProblem] });
    return reply(201, { key: "core", problems: [], pullRequest: 12, url: "https://github.com/acme/defs/pull/12" });
  });
const saves = (fetcher: ReturnType<typeof tornServer>) =>
  fetcher.mock.calls.filter(([url, init]) => url === EDITS && sentBody(init).dryRun !== true).map(([, init]) => sentBody(init));

describe("Factory overview edit mode with a broken station file", () => {
  setupEditable();

  it("Given a factory with a broken station file When Edit floor is clicked Then the readable stations open and the broken file's path, problem and text show", async () => {
    // Given
    mountEditable(tornServer());

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));

    // Then
    const notice = await screen.findByTestId("fe-broken-audit");
    expect(notice.textContent).toContain(TORN.path);
    expect(notice.textContent).toContain(TORN.problem);
    expect(notice.querySelector("pre")!.textContent).toBe(TORN.raw);
    expect(station("review")).toBeTruthy();
  });

  it("Given a factory with a broken station file and review's time limit changed When the engine checks the edit Then audit.md's problem shows and no pull request can be opened", async () => {
    // Given
    const fetcher = tornServer();
    mountEditable(fetcher);
    fireEvent.click(screen.getByTestId("edit-floor"));
    await screen.findByTestId("fe-broken-audit");
    fireEvent.click(screen.getByTestId("station-review"));
    await screen.findByTestId("fe-properties");

    // When
    fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "45m" } });

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-problems").textContent).toContain("1 error"));
    expect(screen.getByTestId<HTMLButtonElement>("fe-open-pr").disabled).toBe(true);
    expect(saves(fetcher)).toEqual([]);
  });

  it("Given a factory with a broken station file When Delete file is clicked on its notice and Open pull request is clicked Then the save deletes the file and the pull request opens", async () => {
    // Given
    const fetcher = tornServer();
    mountEditable(fetcher);
    fireEvent.click(screen.getByTestId("edit-floor"));
    await screen.findByTestId("fe-broken-audit");

    // When
    fireEvent.click(screen.getByTestId("fe-broken-delete-audit"));
    await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-open-pr").disabled).toBe(false));
    fireEvent.click(screen.getByTestId("fe-open-pr"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-pending")).toBeTruthy());
    expect(saves(fetcher).map((s) => s.deletes)).toEqual([[TORN.path]]);
  });

  it("Given audit.md marked for deletion in a held draft that changes review's time limit When audit.md leaves the folder and the floor is edited again Then the save sends no deletes", async () => {
    // Given
    let broken = [TORN];
    const fetcher = vi.fn<Fetcher>((url: string, init?: RequestInit) => {
      if (url !== EDITS) return reply(200, { ...files(), broken });
      const sent = sentBody(init);
      const deletesTorn = Array.isArray(sent.deletes) && sent.deletes.includes(TORN.path);
      if (broken.length === 0 && deletesTorn) return reply(400, { error: "not a file of the factory" });
      if (sent.dryRun === true) return reply(200, { key: "core", problems: [] });
      return reply(201, { key: "core", problems: [], pullRequest: 12, url: "https://github.com/acme/defs/pull/12" });
    });
    mountEditable(fetcher);
    fireEvent.click(screen.getByTestId("edit-floor"));
    fireEvent.click(await screen.findByTestId("fe-broken-delete-audit"));
    fireEvent.click(screen.getByTestId("station-review"));
    await screen.findByTestId("fe-properties");
    fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "45m" } });
    fireEvent.click(screen.getByTestId("fe-done"));
    broken = [];

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-open-pr").disabled).toBe(false));
    fireEvent.click(screen.getByTestId("fe-open-pr"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-pending")).toBeTruthy());
    expect(saves(fetcher).map((s) => s.deletes)).toEqual([[]]);
  });

  it("Given audit.md marked for deletion in a held draft that changes review's time limit When audit.md is replaced with other broken text and the floor is edited again Then the save sends no deletes", async () => {
    // Given
    let broken = [TORN];
    const fetcher = vi.fn<Fetcher>((url: string, init?: RequestInit) => {
      if (url !== EDITS) return reply(200, { ...files(), broken });
      if (sentBody(init).dryRun === true) return reply(200, { key: "core", problems: [] });
      return reply(201, { key: "core", problems: [], pullRequest: 12, url: "https://github.com/acme/defs/pull/12" });
    });
    mountEditable(fetcher);
    fireEvent.click(screen.getByTestId("edit-floor"));
    fireEvent.click(await screen.findByTestId("fe-broken-delete-audit"));
    fireEvent.click(screen.getByTestId("station-review"));
    await screen.findByTestId("fe-properties");
    fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "45m" } });
    fireEvent.click(screen.getByTestId("fe-done"));
    broken = [{ ...TORN, raw: "---\nnext: [end\nA newer audit.\n" }];

    // When
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-open-pr").disabled).toBe(false));
    fireEvent.click(screen.getByTestId("fe-open-pr"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-pending")).toBeTruthy());
    expect(saves(fetcher).map((s) => s.deletes)).toEqual([[]]);
  });

  it("Given a broken station-1.md and no readable station-1 When Add station is clicked Then the new station is station-2", async () => {
    // Given
    mountEditable(tornServer([{ ...TORN, name: "station-1", path: "factories/core/stations/station-1.md" }]));
    fireEvent.click(screen.getByTestId("edit-floor"));
    await screen.findByTestId("fe-broken-station-1");

    // When
    fireEvent.click(screen.getByTestId("fe-add"));

    // Then
    expect(station("station-2")).toBeTruthy();
    expect(screen.queryByTestId("station-station-1")).toBeNull();
  });

  it("Given a kept draft that adds station-1 When the floor is edited again and station-1.md is now broken Then the draft is dropped", async () => {
    // Given
    writeKeptDraft("core", { version: 1, base: files(), draft: addStation(files(), "core"), positions: {} });

    // When
    mountEditable(tornServer([{ ...TORN, name: "station-1", path: "factories/core/stations/station-1.md" }]));
    fireEvent.click(screen.getByTestId("edit-floor"));
    await screen.findByTestId("fe-broken-station-1");

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed"));
    expect(screen.queryByTestId("station-station-1")).toBeNull();
  });
});
