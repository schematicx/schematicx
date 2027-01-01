import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { Overview } from "./Overview";
import type { PullRequestLink, StationInfo, SubIssueLink, WorkItem } from "../issueTypes";

const STATIONS: StationInfo[] = [{ name: "build", title: "Build", agent: true }];
const pr = (number: number, title: string, merged: boolean, spec = false): PullRequestLink => ({ number, title, merged, spec, additions: 10, deletions: 2, url: `https://github.com/o/r/pull/${number}` });
const sub = (number: number, title: string, done: boolean): SubIssueLink => ({ number, title, done, url: `https://github.com/o/r/issues/${number}` });
const ticket = (patch: Partial<WorkItem> = {}): WorkItem => ({
  id: "a", number: 1, ref: "C-1", links: [], title: "T", repo: "o/r", route: ["build"], currentStation: "build", currentTitle: "Build", status: "running", since: 0, stations: {}, agents: [], pullRequests: [], subIssues: [], ...patch,
});
const mount = (t: WorkItem) => render(<Overview workItem={t} stations={STATIONS} onOpenStation={() => undefined} onMessageStation={() => undefined} timelineExpanded={false} onExpandTimeline={() => undefined} onRetry={() => Promise.resolve({ ok: true }) } />);
const section = (name: string) => screen.queryByRole("region", { name });

beforeEach(() => localStorage.clear());
afterEach(cleanup);

describe("the Pull requests section", () => {
  const withPrs = () => ticket({ pullRequests: [pr(12, "Prorate seats", false), pr(5, "Spec: Prorate seats", true, true)] });

  it("Given a ticket with a code PR and a merged spec PR When rendered Then rows show title and number, the merged one dimmed, and the heading counts the PRs", () => {
    // Given
    const t = withPrs();

    // When
    mount(t);

    // Then
    const rows = [...document.querySelectorAll(".pulls .link-row")];
    expect(rows.map((r) => r.querySelector(".link-text")?.textContent)).toEqual(["Prorate seats #12", "Spec: Prorate seats #5"]);
    expect(rows.map((r) => r.classList.contains("finished"))).toEqual([false, true]);
    expect(document.querySelector(".pulls .section-count")?.textContent).toBe("2");
    expect(document.querySelector(".progress-pill")).toBeNull();
  });

  it("Given an open PR When rendered Then its row shows the pull-request icon with the specified paths and no merge icon", () => {
    // Given
    const t = ticket({ pullRequests: [pr(12, "Prorate seats", false)] });

    // When
    mount(t);

    // Then
    const row = document.querySelector(".pulls .link-row")!;
    const icon = row.querySelector('svg[data-icon="pull-request"]')!;
    expect(icon.getAttribute("stroke-width")).toBe("1.5");
    expect([...icon.querySelectorAll("path")].map((p) => p.getAttribute("d"))).toEqual([
      "M4.5 5.1v5.8M11.5 10.9V6.5a2 2 0 0 0-2-2H7",
      "M8.6 2.9L7 4.5l1.6 1.6",
    ]);
    expect(icon.querySelectorAll("circle")).toHaveLength(3);
    expect(row.querySelector('svg[data-icon="merge"]')).toBeNull();
  });

  it("Given a merged PR When rendered Then its row shows the merge icon with the specified paths and no pull-request icon", () => {
    // Given
    const t = ticket({ pullRequests: [pr(5, "Prorate seats", true)] });

    // When
    mount(t);

    // Then
    const row = document.querySelector(".pulls .link-row")!;
    const icon = row.querySelector('svg[data-icon="merge"]')!;
    expect(icon.getAttribute("stroke-linejoin")).toBe("round");
    expect([...icon.querySelectorAll("path")].map((p) => p.getAttribute("d"))).toEqual(["M4.5 5.1v5.8M4.5 5.5c0 2.5 2 2.5 5.4 2.5"]);
    expect(icon.querySelectorAll("circle")).toHaveLength(3);
    expect(row.querySelector('svg[data-icon="pull-request"]')).toBeNull();
  });

  it("Given an open and a merged PR with counts When rendered Then each row shows +added, a U+2212 removed and five blocks", () => {
    // Given
    const t = ticket({ pullRequests: [pr(12, "Open", false), pr(5, "Merged", true)] });

    // When
    mount(t);

    // Then
    const stats = [...document.querySelectorAll(".pulls .diff-stat")];
    expect(stats).toHaveLength(2);
    for (const stat of stats) {
      expect(stat.querySelector(".diff-add")?.textContent).toBe("+10");
      expect(stat.querySelector(".diff-del")?.textContent).toBe("−2");
      expect(stat.querySelectorAll(".diff-block")).toHaveLength(5);
    }
  });

  it("Given a PR with 10 added and 2 removed lines When rendered Then four blocks are green and one is red", () => {
    // Given
    const t = ticket({ pullRequests: [pr(12, "Open", false)] });

    // When
    mount(t);

    // Then
    expect(document.querySelectorAll(".diff-block.add")).toHaveLength(4);
    expect(document.querySelectorAll(".diff-block.del")).toHaveLength(1);
  });

  it("Given a spec PR with counts When rendered Then it shows the group too", () => {
    // Given
    const t = ticket({ pullRequests: [pr(5, "Spec", true, true)] });

    // When
    mount(t);

    // Then
    expect(document.querySelectorAll(".pulls .diff-stat")).toHaveLength(1);
  });

  it("Given PRs with null additions or deletions When rendered Then no group shows", () => {
    // Given
    const t = ticket({ pullRequests: [{ ...pr(1, "A", false), additions: null }, { ...pr(2, "B", false), deletions: null }] });

    // When
    mount(t);

    // Then
    expect(document.querySelectorAll(".pulls .link-row")).toHaveLength(2);
    expect(document.querySelectorAll(".diff-stat")).toHaveLength(0);
  });

  it("Given a PR with an empty, blank or invisible title When rendered Then its row reads Pull request and its number", () => {
    // Given
    const t = ticket({ pullRequests: [pr(631, "", false), pr(632, "   ", false), pr(633, "\u200B", false)] });

    // When
    mount(t);

    // Then
    const texts = [...document.querySelectorAll(".pulls .link-row .link-text")].map((r) => r.textContent);
    expect(texts).toEqual(["Pull request #631", "Pull request #632", "Pull request #633"]);
  });

  it("Given a PR without a stored size When rendered Then its row shows no line counts", () => {
    // Given
    const { additions: _a, deletions: _d, ...rest } = pr(631, "", false);
    const t = ticket({ pullRequests: [rest] });

    // When
    mount(t);

    // Then
    const row = document.querySelector(".pulls .link-row")!;
    expect(row.querySelector(".diff-add")).toBeNull();
    expect(row.querySelector(".diff-del")).toBeNull();
  });

  it("Given a PR with a stored title When rendered Then its row shows that title, not Pull request", () => {
    // Given
    const t = ticket({ pullRequests: [pr(12, "Prorate seats", false)] });

    // When
    mount(t);

    // Then
    expect(document.querySelector(".pulls .link-row .link-text")?.textContent).toBe("Prorate seats #12");
  });

  it("Given a PR row When rendered Then the group is inside the row after the title", () => {
    // Given
    const t = ticket({ pullRequests: [pr(12, "A very long title", false)] });

    // When
    mount(t);

    // Then
    const row = document.querySelector(".pulls .link-row")!;
    expect(row.lastElementChild?.classList.contains("diff-stat")).toBe(true);
    expect(row.querySelector(".link-text")).not.toBeNull();
  });

  it("Given a PR row When rendered Then it links to GitHub in a new tab without opener or referrer", () => {
    // Given
    const t = withPrs();

    // When
    mount(t);

    // Then
    const link = screen.getByRole("link", { name: /Prorate seats #12/ });
    expect(link.getAttribute("href")).toBe("https://github.com/o/r/pull/12");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
  });

  it("Given a PR whose url is not a GitHub pull request When rendered Then the row is shown without a link", () => {
    // Given
    const odd = ticket({ pullRequests: [{ ...pr(3, "Odd", false), url: "javascript:alert(1)" }] });

    // When
    mount(odd);

    // Then
    expect(screen.getByText("Odd", { exact: false })).toBeTruthy();
    expect(screen.queryByRole("link", { name: /Odd/ })).toBeNull();
  });

  it("Given a title with markup and control characters When rendered Then it shows as plain cleaned text", () => {
    // Given
    const marked = ticket({ pullRequests: [pr(4, "<b>bold</b>‮evil", false)] });

    // When
    mount(marked);

    // Then
    expect(document.querySelector(".pulls .link-row b")).toBeNull();
    expect(document.querySelector(".pulls .link-text")?.textContent).toBe("<b>bold</b> evil #4");
  });

  it("Given an Issues and a Pull requests section When the Pull requests header is clicked Then only its rows hide", () => {
    // Given
    mount(ticket({ pullRequests: [pr(12, "A", false)], subIssues: [sub(20, "B", false)] }));

    // When
    fireEvent.click(screen.getByRole("button", { name: /Pull requests/ }));

    // Then
    expect(document.querySelectorAll(".pulls .link-row").length).toBe(0);
    expect(document.querySelectorAll(".issues .link-row").length).toBe(2);
  });

  it("Given the Pull requests section was collapsed When the ticket is mounted again Then it is still collapsed", () => {
    // Given
    mount(ticket({ pullRequests: [pr(12, "A", false)] }));
    fireEvent.click(screen.getByRole("button", { name: /Pull requests/ }));
    cleanup();

    // When
    mount(ticket({ pullRequests: [pr(12, "A", false)] }));

    // Then
    expect(document.querySelectorAll(".pulls .link-row").length).toBe(0);
    expect(screen.getByRole("button", { name: /Pull requests/ }).getAttribute("aria-expanded")).toBe("false");
  });
});

describe("the Issues section", () => {
  it("Given a ticket with PRs and sub-issues When rendered Then Issues comes before Pull requests and each links to GitHub", () => {
    // Given
    const planned = ticket({ pullRequests: [pr(12, "A", false)], subIssues: [sub(20, "First", true), sub(21, "Second", false)] });

    // When
    mount(planned);

    // Then
    const sections = [...document.querySelectorAll(".link-section")].map((s) => s.getAttribute("aria-label"));
    expect(sections).toEqual(["Issues", "Pull requests"]);
    const link = screen.getByRole("link", { name: /Second #21/ });
    expect(link.getAttribute("href")).toBe("https://github.com/o/r/issues/21");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(screen.getByRole("link", { name: /First #20/ }).classList.contains("finished")).toBe(true);
  });

  it("Given a ticket with 4 sub-issues When rendered Then the heading counts 5 and the parent row comes first in tracker order", () => {
    // Given
    const t = ticket({ subIssues: [sub(30, "Done early", true), sub(21, "Open", false), sub(25, "Mid", false), sub(22, "Last", false)] });

    // When
    mount(t);

    // Then
    expect(document.querySelector(".issues .section-count")?.textContent).toBe("5");
    const rows = [...document.querySelectorAll(".issues .link-row")];
    expect(rows.map((r) => r.querySelector(".link-number")?.textContent)).toEqual(["#1", "#30", "#21", "#25", "#22"]);
    expect(rows.map((r) => r.classList.contains("finished"))).toEqual([false, true, false, false, false]);
  });

  it("Given a ticket without sub-issues When rendered Then the heading counts 1 and only the ticket's own issue shows", () => {
    // Given
    const t = ticket();

    // When
    mount(t);

    // Then
    expect(document.querySelector(".issues .section-count")?.textContent).toBe("1");
    expect([...document.querySelectorAll(".issues .link-row")].map((r) => r.textContent)).toEqual(["T #1"]);
  });

  it("Given a work item without an issue When rendered Then the Issues section reads No issue. The factory reports on this page. and has no issue row", () => {
    // Given
    const t = ticket({ number: undefined, title: "Tidy the copy" });

    // When
    mount(t);

    // Then
    expect(screen.getByTestId("issues-none").textContent).toBe("No issue. The factory reports on this page.");
    expect(document.querySelectorAll(".issues .link-row")).toHaveLength(0);
    expect(section("Issues")?.textContent).not.toMatch(/#/);
  });

  it("Given a work item from Jira ticket LS-412 with two sub-tasks When rendered Then the Issues section lists the ticket linking to it and its sub-tasks", () => {
    // Given
    const jira = (key: string) => `https://example.atlassian.net/browse/${key}`;
    const t = ticket({
      number: undefined,
      title: "Snap guides",
      links: [{ tracker: "jira", key: "LS-412", url: jira("LS-412") }],
      subIssues: [
        { number: 413, key: "LS-413", title: "Centres", done: true, url: jira("LS-413") },
        { number: 414, key: "LS-414", title: "Alt", done: false, url: jira("LS-414") },
      ],
    });

    // When
    mount(t);

    // Then
    const rows = [...document.querySelectorAll(".issues .link-row")];
    expect(rows.map((r) => [r.textContent, r.getAttribute("href")])).toEqual([
      ["Snap guides LS-412", jira("LS-412")],
      ["Centres LS-413", jira("LS-413")],
      ["Alt LS-414", jira("LS-414")],
    ]);
    expect(screen.queryByTestId("issues-none")).toBeNull();
  });

  it.each(["youtrack", "constructor"])("Given a work item from ticket YT-7 of an unknown tracker named %s When rendered Then the Issues section lists the ticket", (tracker) => {
    // Given
    const url = "https://youtrack.example/issue/YT-7";
    const t = ticket({ number: undefined, title: "Snap guides", links: [{ tracker, key: "YT-7", url }] });

    // When
    mount(t);

    // Then
    const rows = [...document.querySelectorAll(".issues .link-row")];
    expect(rows.map((r) => [r.querySelector(".link-text")?.textContent, r.getAttribute("href")])).toEqual([["Snap guides YT-7", url]]);
    expect(screen.queryByTestId("issues-none")).toBeNull();
  });

  it("Given a work item from Jira ticket LS-412 over http on another host When rendered Then its row is not a link", () => {
    // Given
    const t = ticket({ number: undefined, title: "Snap guides", links: [{ tracker: "jira", key: "LS-412", url: "http://jira.example.com/browse/LS-412" }] });

    // When
    mount(t);

    // Then
    const row = document.querySelector(".issues .link-row")!;
    expect([row.tagName, row.textContent, row.getAttribute("href")]).toEqual(["DIV", "Snap guides LS-412", null]);
  });

  it("Given a work item from an issue When rendered Then the Issues section has no no-issue line", () => {
    // Given
    const t = ticket();

    // When
    mount(t);

    // Then
    expect(screen.queryByTestId("issues-none")).toBeNull();
  });

  it("Given a ticket with a repo and number When rendered Then the parent row links to its GitHub issue", () => {
    // Given
    const t = ticket({ repo: "o/r", number: 7, title: "Parent" });

    // When
    mount(t);

    // Then
    expect(screen.getByRole("link", { name: /Parent #7/ }).getAttribute("href")).toBe("https://github.com/o/r/issues/7");
  });

  it("Given a ticket whose repo is not owner/name When rendered Then the parent row shows without a link", () => {
    // Given
    const t = ticket({ repo: "not-a-repo", title: "Parent" });

    // When
    mount(t);

    // Then
    expect(screen.getByText("Parent", { exact: false })).toBeTruthy();
    expect(screen.queryByRole("link", { name: /Parent/ })).toBeNull();
  });

  it("Given a ticket with status done When rendered Then the parent row shows the check", () => {
    // Given
    const t = ticket({ status: "done" });

    // When
    mount(t);

    // Then
    const row = document.querySelector(".issues .link-row")!;
    expect(row.querySelector('svg[data-icon="check"]')).not.toBeNull();
    expect(row.querySelector('[data-icon="open-dot"]')).toBeNull();
  });

  it("Given a ticket with status running When rendered Then the parent row shows the open icon", () => {
    // Given
    const t = ticket({ status: "running" });

    // When
    mount(t);

    // Then
    const row = document.querySelector(".issues .link-row")!;
    expect(row.querySelector('[data-icon="open-dot"]')).not.toBeNull();
    expect(row.querySelector('svg[data-icon="check"]')).toBeNull();
  });

  it("Given the Issues section When its heading is clicked Then it collapses and stores factoryIssuesCollapsed", () => {
    // Given
    mount(ticket({ pullRequests: [pr(12, "A", false)] }));

    // When
    fireEvent.click(screen.getByRole("button", { name: /Issues/ }));

    // Then
    expect(document.querySelectorAll(".issues .link-row")).toHaveLength(0);
    expect(document.querySelectorAll(".pulls .link-row")).toHaveLength(1);
    expect(localStorage.getItem("factoryIssuesCollapsed")).not.toBeNull();
    expect(localStorage.getItem("factorySubIssuesCollapsed")).toBeNull();
  });

  it("Given an open sub-issue When rendered Then its row shows the ring with a dot and no check", () => {
    // Given
    const t = ticket({ subIssues: [sub(20, "First", false)] });

    // When
    mount(t);

    // Then
    const row = document.querySelectorAll(".issues .link-row")[1]!;
    expect(row.querySelector(".link-icon.issue")).not.toBeNull();
    expect(row.querySelector('[data-icon="open-dot"]')).not.toBeNull();
    expect(row.querySelector('svg[data-icon="check"]')).toBeNull();
  });

  it("Given a done sub-issue When rendered Then its row shows the ring with the check and no dot", () => {
    // Given
    const t = ticket({ subIssues: [sub(20, "First", true)] });

    // When
    mount(t);

    // Then
    const row = document.querySelectorAll(".issues .link-row")[1]!;
    const check = row.querySelector('svg[data-icon="check"]')!;
    expect(row.querySelector(".link-icon.done")).not.toBeNull();
    expect(check.getAttribute("stroke-width")).toBe("2.4");
    expect(check.getAttribute("viewBox")).toBe("0 0 12 12");
    expect(check.querySelector("path")!.getAttribute("d")).toBe("M2.5 6.3l2.3 2.3 4.7-5");
    expect(row.querySelector('[data-icon="open-dot"]')).toBeNull();
  });

  it("Given sub-issues When rendered Then rows show only the title and number, with no counts or blocks", () => {
    // Given
    const t = ticket({ subIssues: [sub(20, "First", false), sub(21, "Second", true)] });

    // When
    mount(t);

    // Then
    const rows = [...document.querySelectorAll(".issues .link-row")];
    expect(rows.map((r) => r.textContent)).toEqual(["T #1", "First #20", "Second #21"]);
    expect(document.querySelectorAll(".issues .diff-stat")).toHaveLength(0);
  });

  it("Given a ticket with two sub-issues When rendered Then the parent and sub rows carry their tree classes and lines", () => {
    // Given
    const t = ticket({ subIssues: [sub(20, "First", false), sub(21, "Second", false)] });

    // When
    mount(t);

    // Then
    const rows = [...document.querySelectorAll(".issues .link-row")];
    expect(rows.map((r) => r.className.replace(" finished", ""))).toEqual(["link-row issue-parent", "link-row issue-sub", "link-row issue-sub last"]);
    expect(rows.map((r) => r.querySelectorAll(".tree-v").length)).toEqual([0, 1, 1]);
    expect(rows.map((r) => r.querySelectorAll(".tree-h").length)).toEqual([0, 1, 1]);
  });

  it("Given a ticket without sub-issues When rendered Then no tree line elements exist", () => {
    // Given
    const t = ticket();

    // When
    mount(t);

    // Then
    expect(document.querySelectorAll(".tree-v, .tree-h")).toHaveLength(0);
  });

  it("Given a done ticket and a merged PR When rendered Then the issue row is not under the muted pulls scope and the PR is", () => {
    // Given
    const t = ticket({ status: "done", pullRequests: [pr(5, "Merged", true)] });

    // When
    mount(t);

    // Then
    expect(document.querySelector(".issues .link-row")!.closest(".link-section.pulls")).toBeNull();
    expect(document.querySelector(".pulls .link-row.finished")!.closest(".link-section.pulls")).not.toBeNull();
  });

  it("Given issue rows When rendered Then each row has only icon and text and no right-side content", () => {
    // Given
    const t = ticket({ subIssues: [sub(20, "First", true)] });

    // When
    mount(t);

    // Then
    for (const row of document.querySelectorAll(".issues .link-row")) {
      expect(row.lastElementChild?.classList.contains("link-text")).toBe(true);
    }
    expect(document.querySelectorAll(".issues .diff-stat")).toHaveLength(0);
  });

  it("Given a sub-issue with an unsafe url When rendered Then it is a div and a safe one is an anchor opening a new tab", () => {
    // Given
    const t = ticket({ subIssues: [{ ...sub(20, "Odd", false), url: "javascript:alert(1)" }, sub(21, "Fine", false)] });

    // When
    mount(t);

    // Then
    const rows = [...document.querySelectorAll(".issues .link-row")];
    expect(rows.map((r) => r.tagName)).toEqual(["A", "DIV", "A"]);
    expect(rows[2]!.getAttribute("target")).toBe("_blank");
  });

  it("Given a ticket without PRs When rendered Then only the Issues section shows and no Sub-issues section exists", () => {
    // Given
    const bare = ticket();

    // When
    mount(bare);

    // Then
    expect(section("Issues")).not.toBeNull();
    expect(section("Pull requests")).toBeNull();
    expect(section("Sub-issues")).toBeNull();
  });
});
