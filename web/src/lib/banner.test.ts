import { expect, test } from "vitest";
import type { WorkItemDetailResponse } from "../types";
import { bannerOf } from "./banner";

const RUNNING: WorkItemDetailResponse = {
  id: "w-13",
  issue: 142,
  title: "Snap guides between frames",
  repo: "acme/layout-studio",
  station: "Build",
  status: "running",
  startedAt: "2026-12-03T13:20:00Z",
  elapsedSeconds: 252,
  seq: 1,
  run: { startedAt: "2026-12-03T13:20:00Z", elapsedSeconds: 252, entries: [] },
  agents: [{ station: "Build", number: 1, status: "running", startedAt: "2026-12-03T13:20:00Z" }],
};

test("Given a running run When choosing the banner Then it says the station is running since its start, for how long", () => {
  // Given
  const wire = RUNNING;

  // When
  const banner = bannerOf(wire, "Europe/Stockholm");

  // Then
  expect(banner).toEqual({
    title: "Build is running",
    body: "Started at 14:20, running for 4m 12s. Open its chat to follow along.",
  });
});

test("Given a station visited twice When choosing the banner Then it names the current agent with its number", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    agents: [
      { station: "Build", number: 1, status: "done", startedAt: "2026-12-03T12:00:00Z", endedAt: "2026-12-03T12:10:00Z" },
      { station: "Review", number: 1, status: "done", startedAt: "2026-12-03T12:10:00Z", endedAt: "2026-12-03T12:20:00Z" },
      { station: "Build", number: 2, status: "running", startedAt: "2026-12-03T13:20:00Z" },
    ],
  };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner.title).toBe("Build (2) is running");
});

test("Given a finished run When choosing the banner Then it says when it was done and how long it ran", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    station: "Docs",
    status: "done",
    run: { ...RUNNING.run, endedAt: "2026-12-03T12:09:00Z", elapsedSeconds: 400 },
    agents: [{ station: "Docs", number: 1, status: "done", startedAt: "2026-12-03T12:02:00Z", endedAt: "2026-12-03T12:09:00Z" }],
  };

  // When
  const banner = bannerOf(wire, "Europe/Stockholm");

  // Then
  expect(banner).toEqual({
    title: "Docs finished",
    body: "Done at 13:09 after 6m 40s. Its summary is the last message in its chat.",
  });
});

test("Given a failed run When choosing the banner Then it gives the server's reason", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    status: "failed",
    run: { ...RUNNING.run, endedAt: "2026-12-03T13:50:00Z", failureReason: "Stopped at the time limit." },
  };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner).toEqual({ title: "Build failed", body: "Stopped at the time limit." });
});

test("Given a work item waiting for the person When choosing the banner Then it says the agent waits and to answer in its chat", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    status: "needs-input",
    agents: [{ station: "Build", number: 1, status: "waiting", startedAt: "2026-12-03T13:20:00Z" }],
  };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(`${banner.title}. ${banner.body}`).toBe("Build is waiting for you. Open its chat to answer.");
});

test("Given a waiting second visit to a station When choosing the banner Then it names that agent with its number", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    status: "needs-input",
    agents: [
      { station: "Build", number: 1, status: "done", startedAt: "2026-12-03T12:00:00Z", endedAt: "2026-12-03T12:10:00Z" },
      { station: "Build", number: 2, status: "waiting", startedAt: "2026-12-03T13:20:00Z" },
    ],
  };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner.title).toBe("Build (2) is waiting for you");
});
