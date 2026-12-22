import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { readStyles } from "../test/readStyles";
import type { AgentView, StationInfo, WorkItem } from "../issueTypes";
import { WorkItemHeader } from "./WorkItemHeader";

afterEach(cleanup);

const workItem = (patch: Partial<WorkItem> = {}): WorkItem => ({
  id: "t1", number: 7, ref: "C-7", links: [], title: "Add tests for GuardedMerge", repo: "o/r", route: [], currentStation: "build", currentTitle: "Build", status: "idle", since: 0,
  agents: [], pullRequests: [], subIssues: [], stations: {}, ...patch,
});

const mount = (t: WorkItem) =>
  render(<WorkItemHeader workItem={t} stations={[]} />);

describe("started by", () => {
  it("Given a work item a station started When the header shows Then it reads started by that station's title", () => {
    // When
    const { container } = mount(workItem({ startedBy: "Test gaps" }));

    // Then
    expect(container.querySelector(".ticket-started-by")!.textContent).toBe("started by Test gaps");
  });

  it("Given a work item from a person's issue When the header shows Then it says nothing about a starter", () => {
    // When
    const { container } = mount(workItem());

    // Then
    expect(container.querySelector(".ticket-started-by")).toBeNull();
  });

  it("Given a station title with markup When the header shows Then it is plain text, not elements", () => {
    // When
    const { container } = mount(workItem({ startedBy: "<img src=x onerror=alert(1)>" }));

    // Then
    expect(container.querySelector(".ticket-started-by img")).toBeNull();
    expect(container.querySelector(".ticket-started-by")!.textContent).toBe("started by <img src=x onerror=alert(1)>");
  });
});

describe("title tooltip", () => {
  it("Given a work item C-7 with a long title When the header shows Then the title's tooltip is the full title without the ref", () => {
    // Given
    const title = "Fix the sort order of done tickets on the floor page, the Work items list and search results, which put the oldest merged ticket first after a page reload";

    // When
    const { container } = mount(workItem({ title }));

    // Then
    expect(container.querySelector(".ticket-head-title")!.getAttribute("title")).toBe(title);
  });

  it("Given a title with markup and a bidi override When the header shows Then the tooltip is the title drawn cleaned", () => {
    // When
    const { container } = mount(workItem({ title: "Fix <b>sort</b>\u202E order\u0007 now" }));

    // Then
    expect(container.querySelector(".ticket-head-title")!.getAttribute("title")).toBe("Fix <b>sort</b> order now");
  });
});

// Noon UTC falls on the same calendar day in every time zone from UTC-11 to UTC+11.
const NOV_3 = Date.UTC(2026, 10, 3, 12);

describe("source line", () => {
  it("Given an issue mkarlsson opened on 3 Nov When the header shows Then the line reads the key, GitHub and who opened it when", () => {
    // Given
    const t = workItem({ repo: "acme/web", number: 118, openedBy: "mkarlsson", openedAt: NOV_3 });

    // When
    mount(t);

    // Then
    expect(screen.getByTestId("ticket-source").textContent).toBe("acme/web#118 · GitHub · opened by mkarlsson on 3 Nov");
  });

  it("Given an issue key When the header shows Then the key sits in its own span set in 12px Geist Mono", () => {
    // Given
    const css = readStyles();

    // When
    mount(workItem({ repo: "acme/web", number: 118 }));

    // Then
    expect(screen.getByTestId("ticket-source").querySelector(".src-key")!.textContent).toBe("acme/web#118");
    expect(css).toMatch(/\.ticket-source \.src-key \{\s*font: 500 12px var\(--mono\);/);
    expect(css).toMatch(/--mono: "Geist Mono"/);
  });

  it("Given a work item with no author or open date When the header shows Then the line is the key and GitHub with no opened by text", () => {
    // Given
    const t = workItem({ repo: "acme/web", number: 7 });

    // When
    mount(t);

    // Then
    const text = screen.getByTestId("ticket-source").textContent;
    expect(text).toBe("acme/web#7 · GitHub");
    expect(text).not.toContain("opened by");
    expect(text).not.toContain("undefined");
  });

  it("Given an author but no open date When the header shows Then no opened by text appears", () => {
    // Given
    const t = workItem({ repo: "acme/web", number: 7, openedBy: "octo" });

    // When
    mount(t);

    // Then
    expect(screen.getByTestId("ticket-source").textContent).toBe("acme/web#7 · GitHub");
  });

  it("Given an open date but an empty author When the header shows Then no opened by text appears", () => {
    // Given
    const t = workItem({ repo: "acme/web", number: 7, openedBy: "", openedAt: NOV_3 });

    // When
    mount(t);

    // Then
    expect(screen.getByTestId("ticket-source").textContent).toBe("acme/web#7 · GitHub");
  });

  it("Given a work item without an issue jdoe started at Triage on 3 Nov When the header shows Then the line reads Triage · Run · started by jdoe on 3 Nov", () => {
    // Given
    const t = workItem({ number: undefined, currentStation: "triage", currentTitle: "Triage", openedBy: "jdoe", openedAt: NOV_3 });

    // When
    render(<WorkItemHeader workItem={t} stations={[station("triage", "Triage")]} />);

    // Then
    expect(screen.getByTestId("ticket-source").textContent).toBe("Triage · Run · started by jdoe on 3 Nov");
  });

  it("Given a work item without an issue numbered C-7 When the header shows Then the title reads C-7 and the title with no issue link", () => {
    // Given
    const t = workItem({ number: undefined, ref: "C-7", links: [], title: "Tidy the copy" });

    // When
    const { container } = mount(t);

    // Then
    expect(container.querySelector(".ticket-head-title")!.textContent).toBe("C-7 Tidy the copy");
    expect(container.querySelector(".tracker-link")).toBeNull();
  });

  it("Given a work item C-3 from issue 937 When the header shows Then #937 with the GitHub mark links to the issue next to C-3", () => {
    // Given
    const url = "https://github.com/o/r/issues/937";
    const t = workItem({ number: 937, ref: "C-3", links: [{ tracker: "github", key: "o/r#937", url }] });

    // When
    const { container } = mount(t);

    // Then
    const link = container.querySelector<HTMLAnchorElement>(".ticket-links a.tracker-link")!;
    expect(container.querySelector(".ticket-num")!.textContent).toBe("C-3");
    expect(link.textContent).toBe("#937");
    expect(link.getAttribute("href")).toBe(url);
    expect(link.querySelector('[data-testid="github-mark"]')).not.toBeNull();
  });

  it("Given an author holding a bidi override and control characters When the header shows Then the author is drawn cleaned", () => {
    // Given
    const t = workItem({ repo: "acme/web", number: 7, openedBy: "oc\u202Eto\u0007‏x", openedAt: NOV_3 });

    // When
    mount(t);

    // Then
    const text = screen.getByTestId("ticket-source").textContent;
    expect(text).toBe("acme/web#7 · GitHub · opened by oc to x on 3 Nov");
    expect(["\u202E", "\u0007", "\u200F"].filter((c) => text.includes(c))).toEqual([]);
  });
});

describe("floor button", () => {
  const BUGS = { key: "bugs", name: "Bug fixes" };
  const mountFloor = (agent?: AgentView, onFloor = vi.fn()) => {
    render(
      <WorkItemHeader workItem={workItem()} stations={[]} agent={agent} floor={BUGS} onFloor={onFloor} />,
    );
    return onFloor;
  };

  it("Given the work item's floor and its overview shown When the header shows Then the floor button reads the floor name with an icon", () => {
    // When
    mountFloor();

    // Then
    const button = screen.getByTestId("ticket-floor");
    expect(button.textContent).toBe("Bug fixes");
    expect(button.querySelector("svg")).not.toBeNull();
    expect(screen.getByRole("button", { name: "Go to Bug fixes floor" })).toBe(button);
  });

  it("Given the floor button When it is clicked Then onFloor gets the floor's key", () => {
    // Given
    const onFloor = mountFloor();

    // When
    fireEvent.click(screen.getByTestId("ticket-floor"));

    // Then
    expect(onFloor).toHaveBeenCalledWith("bugs");
  });

  it("Given an agent page shown When the header shows Then there is no floor button", () => {
    // When
    mountFloor({ station: "build", number: 1, session: "s1", state: "running", startedAt: 1 });

    // Then
    expect(screen.queryByTestId("ticket-floor")).toBeNull();
  });

  it("Given a work item from issue 937 and its floor When the header shows Then the issue link and floor button sit together after the title", () => {
    // Given
    const t = workItem({ number: 937, links: [{ tracker: "github", key: "o/r#937", url: "https://github.com/o/r/issues/937" }] });

    // When
    render(<WorkItemHeader workItem={t} stations={[]} floor={BUGS} onFloor={vi.fn()} />);

    // Then
    const group = screen.getByRole("heading", { level: 2 }).nextElementSibling!;
    expect(group.querySelector(".ticket-links a.tracker-link")!.textContent).toBe("#937");
    expect(group.lastElementChild).toBe(screen.getByTestId("ticket-floor"));
  });

  it("Given no floor When the header shows Then there is no floor button", () => {
    // When
    mount(workItem());

    // Then
    expect(screen.queryByTestId("ticket-floor")).toBeNull();
  });
});

const station = (name: string, title: string): StationInfo => ({ name, title, agent: true });

const FIRST_REVIEW: AgentView = { station: "review", number: 1, session: "s1", state: "done", startedAt: 1 };
const SECOND_REVIEW: AgentView = { station: "review", number: 2, session: "s2", state: "running", startedAt: 2 };

describe("agent page head", () => {
  const BUGS = { key: "bugs", name: "Bug fixes" };
  const reviewedTwice = () =>
    workItem({
      number: 118, repo: "acme/web", title: "Prorate seat changes mid-cycle", startedBy: "Test gaps", agents: [FIRST_REVIEW, SECOND_REVIEW],
    });
  const mountHead = (agent?: AgentView, focusTitle = 0) =>
    <WorkItemHeader workItem={reviewedTwice()} stations={[station("review", "Review")]} agent={agent} floor={BUGS} onFloor={vi.fn()} focusTitle={focusTitle} />;

  it("Given the second Review agent shown When the header shows Then the title is Review (2) and the line is the floor ref and its state", () => {
    // When
    render(mountHead(SECOND_REVIEW));

    // Then
    expect(screen.getByTestId("agent-title").textContent).toBe("Review (2)");
    expect(screen.getByTestId("agent-sub").textContent).toBe("C-7 · running");
  });

  it("Given a Review agent whose newest run was on codex When the header shows Then the line names Codex between the ref and its state", () => {
    // When
    render(mountHead({ ...SECOND_REVIEW, provider: "codex" }));

    // Then
    expect(screen.getByTestId("agent-sub").textContent).toBe("C-7 · Codex · running");
  });

  it("Given a Review agent whose newest run was on claude When the header shows Then the line does not name Codex", () => {
    // When
    render(mountHead({ ...SECOND_REVIEW, provider: "claude" }));

    // Then
    expect(screen.getByTestId("agent-sub").textContent).toBe("C-7 · running");
  });

  it("Given an agent shown with a floor passed When the header shows Then the work item's title, starter, source line and floor button are absent", () => {
    // When
    const { container } = render(mountHead(SECOND_REVIEW));

    // Then
    expect(container.querySelector(".ticket-head-title")).toBeNull();
    expect(screen.queryByText(/Prorate seat changes mid-cycle/)).toBeNull();
    expect(container.querySelector(".ticket-started-by")).toBeNull();
    expect(screen.queryByTestId("ticket-source")).toBeNull();
    expect(screen.queryByTestId("ticket-floor")).toBeNull();
  });

  it("Given the overview with a floor passed When the header shows Then the title, source line and floor button show and no agent title", () => {
    // When
    const { container } = render(mountHead());

    // Then
    expect(container.querySelector(".ticket-head-title")!.textContent).toBe("C-7 Prorate seat changes mid-cycle");
    expect(screen.getByTestId("ticket-source")).toBeTruthy();
    expect(screen.getByTestId("ticket-floor")).toBeTruthy();
    expect(screen.queryByTestId("agent-title")).toBeNull();
  });
});

describe("header chrome", () => {
  it("Given an agent page of a station that ran twice When the header shows Then there is no tablist and no tab", () => {
    // Given
    const t = workItem({ agents: [FIRST_REVIEW, SECOND_REVIEW] });

    // When
    render(<WorkItemHeader workItem={t} stations={[station("review", "Review")]} agent={SECOND_REVIEW} />);

    // Then
    expect(screen.queryByRole("tablist")).toBeNull();
    expect(screen.queryAllByRole("tab")).toEqual([]);
  });

  it("Given a work item from an issue When the header shows Then there is no Open on GitHub link", () => {
    // When
    mount(workItem({ repo: "acme/web", number: 118 }));

    // Then
    expect(screen.queryByRole("link", { name: /Open on GitHub/ })).toBeNull();
    expect(screen.queryByText(/Open on GitHub/)).toBeNull();
  });
});

describe("focus on the shown view", () => {
  const header = (agent: AgentView | undefined, focusTitle: number) => (
    <WorkItemHeader workItem={workItem({ agents: [FIRST_REVIEW] })} stations={[station("build", "Build"), station("review", "Review")]} agent={agent} focusTitle={focusTitle} />
  );

  it("Given the overview shown When focus is asked for Then the work item title has focus", () => {
    // Given
    const { rerender, container } = render(header(undefined, 0));

    // When
    rerender(header(undefined, 1));

    // Then
    expect(document.activeElement).toBe(container.querySelector(".ticket-head-title"));
  });

  it("Given an agent page shown When focus is asked for Then the agent title has focus", () => {
    // Given
    const { rerender } = render(header(FIRST_REVIEW, 0));

    // When
    rerender(header(FIRST_REVIEW, 1));

    // Then
    expect(document.activeElement).toBe(screen.getByTestId("agent-title"));
  });
});
