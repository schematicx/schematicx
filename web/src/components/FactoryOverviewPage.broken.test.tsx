import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { Fetcher } from "../api";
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
// Core's stations with one broken file; each edit, dry run or save, answers clean.
const tornServer = () =>
  vi.fn<Fetcher>((url: string, init?: RequestInit) => {
    if (url === EDITS) return sentBody(init).dryRun === true ? reply(200, { key: "core", problems: [] }) : reply(201, { key: "core", problems: [], pullRequest: 12, url: "https://github.com/acme/defs/pull/12" });
    return reply(200, { ...files(), broken: [TORN] });
  });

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

  it("Given a factory with a broken station file When an edit of a readable station is saved Then no delete of the broken file is sent", async () => {
    // Given
    const fetcher = tornServer();
    mountEditable(fetcher);
    fireEvent.click(screen.getByTestId("edit-floor"));
    await screen.findByTestId("fe-broken-audit");
    fireEvent.click(screen.getByTestId("station-review"));
    await screen.findByTestId("fe-properties");
    fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "45m" } });

    // When
    fireEvent.click(screen.getByTestId("fe-open-pr"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-pending")).toBeTruthy());
    const saves = fetcher.mock.calls.filter(([url, init]) => url === EDITS && sentBody(init).dryRun !== true).map(([, init]) => sentBody(init));
    expect(saves.map((s) => s.deletes)).toEqual([[]]);
  });
});
