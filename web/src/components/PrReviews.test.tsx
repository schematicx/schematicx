import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { Overview } from "./Overview";
import type { PullRequestLink, StationInfo, WorkItem } from "../issueTypes";
import type { PullRequestReview } from "../types";
import { clockTime } from "../lib/text";

const STATIONS: StationInfo[] = [{ name: "build", title: "Build", agent: true }];
const AVATAR = "https://avatars.githubusercontent.com/u/1?v=4";
const AT = Date.UTC(2026, 10, 2, 12, 1);
const pr = (patch: Partial<PullRequestLink> = {}): PullRequestLink => ({
  number: 12, title: "Prorate seats", merged: false, spec: false, additions: 10, deletions: 2, url: "https://github.com/o/r/pull/12", ...patch,
});
const review = (patch: Partial<PullRequestReview> & Pick<PullRequestReview, "login" | "name">): PullRequestReview => ({
  kind: "agent", state: "approved", avatar: AVATAR, ...patch,
});
const ticket = (pullRequests: PullRequestLink[]): WorkItem => ({
  id: "a", number: 1, ref: "C-1", links: [], title: "T", repo: "o/r", route: ["build"], currentStation: "build", currentTitle: "Build", status: "running", since: 0, stations: {}, agents: [], pullRequests, subIssues: [],
});
const mount = (t: WorkItem) => render(<Overview workItem={t} stations={STATIONS} onOpenStation={() => undefined} onMessageStation={() => undefined} timelineExpanded={false} onExpandTimeline={() => undefined} onRetry={() => Promise.resolve({ ok: true })} />);
const row = () => document.querySelector(".pulls .link-row")!;

beforeEach(() => localStorage.clear());
afterEach(cleanup);

describe("a pull request's reviewers", () => {
  it("Given three reviewers When rendered Then they end the row in the given order, each with its state's badge", () => {
    // Given
    const reviews = [
      review({ login: "schematicx-amberjack[bot]", name: "amberjack", state: "approved" }),
      review({ login: "coderabbitai[bot]", name: "CodeRabbit", kind: "app", state: "requested" }),
      review({ login: "mkarlsson", name: "mkarlsson", kind: "person", state: "changes_requested" }),
    ];

    // When
    mount(ticket([pr({ reviews })]));

    // Then
    const faces = [...row().querySelectorAll(".pr-faces .pr-face")];
    expect(faces.map((f) => f.getAttribute("data-testid"))).toEqual(["review-schematicx-amberjack[bot]", "review-coderabbitai[bot]", "review-mkarlsson"]);
    expect(faces.map((f) => [...f.classList].filter((c) => c !== "pr-face"))).toEqual([["approved"], ["requested"], ["changes_requested"]]);
    expect(faces.every((f) => f.querySelector(".pr-face-badge path") !== null)).toBe(true);
    expect(row().lastElementChild?.classList.contains("pr-faces")).toBe(true);
  });

  it("Given a reviewer with a time When rendered Then its avatar is labelled with its name, state and time", () => {
    // Given
    const reviews = [review({ login: "schematicx-amberjack[bot]", name: "amberjack", state: "approved", at: AT })];

    // When
    mount(ticket([pr({ reviews })]));

    // Then
    expect(screen.getByRole("img", { name: `amberjack: approved at ${clockTime(AT)}` })).toBeTruthy();
  });

  it("Given a reviewer without a time When rendered Then its label holds its name and state only", () => {
    // Given
    const reviews = [review({ login: "coderabbitai[bot]", name: "CodeRabbit", kind: "app", state: "requested" })];

    // When
    mount(ticket([pr({ reviews })]));

    // Then
    expect(screen.getByRole("img", { name: "CodeRabbit: review requested" })).toBeTruthy();
  });

  it("Given reviewers When rendered Then the diff sits under the title", () => {
    // Given
    const reviews = [review({ login: "mkarlsson", name: "mkarlsson", kind: "person" })];

    // When
    mount(ticket([pr({ reviews })]));

    // Then
    const stack = row().querySelector(".link-text.pr-title-stack")!;
    expect(stack.querySelector(".pr-title-line")?.textContent).toBe("Prorate seats #12");
    expect(stack.querySelector(".diff-stat")).not.toBeNull();
  });

  it("Given a GitHub avatar URL When rendered Then the avatar is that image", () => {
    // Given
    const reviews = [review({ login: "mkarlsson", name: "mkarlsson", kind: "person" })];

    // When
    mount(ticket([pr({ reviews })]));

    // Then
    const face = screen.getByTestId("review-mkarlsson");
    expect(face.querySelector("img")?.getAttribute("src")).toBe(AVATAR);
  });

  it("Given an avatar URL outside GitHub's avatar host When rendered Then no image is loaded and the name's first letter shows", () => {
    // Given
    const reviews = [review({ login: "mkarlsson", name: "mkarlsson", kind: "person", avatar: "https://evil.example.com/a.png" })];

    // When
    mount(ticket([pr({ reviews })]));

    // Then
    const face = screen.getByTestId("review-mkarlsson");
    expect(face.querySelector("img")).toBeNull();
    expect(face.querySelector(".pr-face-avatar.letter")?.textContent).toBe("M");
  });

  it("Given a GitHub avatar that fails to load When the image errors Then the name's first letter shows instead", () => {
    // Given
    const reviews = [review({ login: "coderabbitai[bot]", name: "CodeRabbit", kind: "app" })];
    mount(ticket([pr({ reviews })]));
    const face = screen.getByTestId("review-coderabbitai[bot]");

    // When
    fireEvent.error(face.querySelector("img")!);

    // Then
    expect(face.querySelector("img")).toBeNull();
    expect(within(face).getByText("C").classList.contains("letter")).toBe(true);
  });

  it.each([
    ["absent", undefined],
    ["empty", []],
  ])("Given a pull request whose reviews are %s When rendered Then the row is the title, number and diff alone", (_case, reviews) => {
    // Given
    const t = ticket([pr(reviews === undefined ? {} : { reviews })]);

    // When
    mount(t);

    // Then
    expect([...row().children].map((c) => c.className)).toEqual(["link-icon pr-open", "link-text", "diff-stat"]);
    expect(row().querySelector(".link-text")?.textContent).toBe("Prorate seats #12");
  });

  it("Given an untitled pull request with reviewers When rendered Then it still shows Pull request and its number", () => {
    // Given
    const reviews = [review({ login: "mkarlsson", name: "mkarlsson", kind: "person" })];

    // When
    mount(ticket([pr({ title: "", reviews })]));

    // Then
    expect(row().querySelector(".pr-title-line")?.textContent).toBe("Pull request #12");
  });
});
