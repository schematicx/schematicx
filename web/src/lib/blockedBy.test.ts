import { describe, expect, it } from "vitest";
import { blockedByText, heldText } from "./blockedBy";
import type { WorkItem } from "../issueTypes";

const ticket = (status: WorkItem["status"], blockers?: number[]): WorkItem => ({
  id: "t1", number: 1, ref: "C-1", links: [], title: "T", repo: "o/r", route: [], currentStation: "triage", currentTitle: "Triage", status, since: 0, agents: [], pullRequests: [], subIssues: [], stations: {}, ...(blockers && { blockers }),
});

describe("blockedByText", () => {
  it("Given one blocker When turned into text Then it reads Blocked by #N", () => {
    // When
    const text = blockedByText([12]);

    // Then
    expect(text).toBe("Blocked by #12");
  });

  it("Given two blockers When turned into text Then it names the first and 1 more", () => {
    // When
    const text = blockedByText([12, 14]);

    // Then
    expect(text).toBe("Blocked by #12 and 1 more");
  });

  it("Given three blockers When turned into text Then it names the first and 2 more", () => {
    // When
    const text = blockedByText([12, 14, 15]);

    // Then
    expect(text).toBe("Blocked by #12 and 2 more");
  });

  it("Given no blockers When turned into text Then there is no text", () => {
    // When
    const texts = [blockedByText([]), blockedByText(undefined)];

    // Then
    expect(texts).toEqual([null, null]);
  });
});

describe("heldText", () => {
  it("Given a held ticket with blockers When asked Then it gives the text", () => {
    // When
    const text = heldText(ticket("held", [12]));

    // Then
    expect(text).toBe("Blocked by #12");
  });

  it("Given an idle ticket with blockers When asked Then there is no text", () => {
    // When
    const text = heldText(ticket("idle", [12]));

    // Then
    expect(text).toBeNull();
  });
});
