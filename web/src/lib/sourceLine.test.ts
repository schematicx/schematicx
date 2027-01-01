import { describe, expect, it } from "vitest";
import { sourceLine, sourceText } from "./sourceLine";

// Noon UTC falls on the same calendar day in every time zone from UTC-11 to UTC+11.
const NOV_3 = Date.UTC(2026, 10, 3, 12);

describe("sourceLine", () => {
  it("Given an issue mkarlsson opened on 3 Nov When the line is built Then it reads the key, GitHub and opened by mkarlsson on 3 Nov", () => {
    // Given
    const ticket = { repo: "acme/web", number: 118, openedBy: "mkarlsson", openedAt: NOV_3 };

    // When
    const line = sourceLine(ticket);

    // Then
    expect(sourceText(line)).toBe("acme/web#118 · GitHub · opened by mkarlsson on 3 Nov");
  });

  it.each([
    ["jira", "ABC-12", "Jira"],
    ["linear", "ENG-212", "Linear"],
    ["youtrack", "YT-7", "youtrack"],
  ])("Given a work item from %s ticket %s with no issue number When the line is built Then it reads the key and %s", (tracker, key, name) => {
    // Given
    const ticket = { repo: "acme/web", links: [{ tracker, key, url: null }] };

    // When
    const line = sourceLine(ticket);

    // Then
    expect(line).toStrictEqual({ key, parts: [name] });
  });

  it("Given a GitHub work item with its issue link When the line is built Then it reads o/r#n and GitHub", () => {
    // Given
    const ticket = { repo: "o/r", number: 9, links: [{ tracker: "github", key: "o/r#9", url: "https://github.com/o/r/issues/9" }] };

    // When
    const line = sourceLine(ticket);

    // Then
    expect(sourceText(line)).toBe("o/r#9 · GitHub");
  });

  it("Given a work item without a repo When the line is built Then it has no #n key and says no repo is chosen yet", () => {
    // Given
    const ticket = { repo: "", number: 7, currentStation: "build", currentTitle: "Build" };

    // When
    const line = sourceLine(ticket);

    // Then
    expect(line).toStrictEqual({ key: "Build", parts: ["No repo chosen yet"] });
  });

  it("Given a ticket with no author or open date When the line is built Then it holds only the key and GitHub", () => {
    // Given
    const ticket = { repo: "acme/web", number: 7 };

    // When
    const line = sourceLine(ticket);

    // Then
    expect(line).toStrictEqual({ key: "acme/web#7", parts: ["GitHub"] });
  });

  it("Given an author but no open date When the line is built Then it leaves out the opened by part", () => {
    // Given
    const ticket = { repo: "acme/web", number: 7, openedBy: "octo" };

    // When
    const line = sourceLine(ticket);

    // Then
    expect(sourceText(line)).toBe("acme/web#7 · GitHub");
  });

  it("Given an open date but an author that is only blanks When the line is built Then it leaves out the opened by part", () => {
    // Given
    const ticket = { repo: "acme/web", number: 7, openedBy: "  ", openedAt: NOV_3 };

    // When
    const line = sourceLine(ticket);

    // Then
    expect(sourceText(line)).toBe("acme/web#7 · GitHub");
  });

  it("Given a work item without an issue jdoe started on 3 Nov that first ran at Triage When the line is built Then it reads Triage, Run and started by jdoe on 3 Nov", () => {
    // Given
    const run = { repo: "acme/web", openedBy: "jdoe", openedAt: NOV_3, currentStation: "build", currentTitle: "Build", agents: [{ station: "build", number: 1, session: "s2", startedAt: 200, state: "running" as const }, { station: "triage", number: 1, session: "s1", startedAt: 100, finishedAt: 150, state: "done" as const }] };
    const stations = [{ name: "triage", title: "Triage" }, { name: "build", title: "Build" }];

    // When
    const line = sourceLine(run, stations);

    // Then
    expect(sourceText(line)).toBe("Triage · Run · started by jdoe on 3 Nov");
  });

  it("Given a work item without an issue that has not run yet When the line is built Then its key is the station it waits at", () => {
    // Given
    const run = { repo: "acme/web", openedBy: "jdoe", openedAt: NOV_3, currentStation: "triage", currentTitle: "Triage", agents: [] };

    // When
    const line = sourceLine(run);

    // Then
    expect(sourceText(line)).toBe("Triage · Run · started by jdoe on 3 Nov");
  });

  it("Given a work item without an issue and no starter When the line is built Then it holds the entry station and Run, never a # key", () => {
    // Given
    const run = { repo: "acme/web", currentStation: "triage", currentTitle: "Triage" };

    // When
    const line = sourceLine(run);

    // Then
    expect(line).toStrictEqual({ key: "Triage", parts: ["Run"] });
  });

  it("Given an author holding a bidi override and a newline When the line is built Then the author is cleaned", () => {
    // Given
    const ticket = { repo: "acme/web", number: 7, openedBy: "oc‮to\nx", openedAt: NOV_3 };

    // When
    const line = sourceLine(ticket);

    // Then
    expect(line.parts[1]).toBe("opened by oc to x on 3 Nov");
  });
});
