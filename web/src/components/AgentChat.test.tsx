import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { WORK_ITEM_DETAILS } from "../fixtures/sample";
import { AgentChat } from "./AgentChat";

afterEach(cleanup);

test("Given a chat shown from the top When the same entries come again Then it stays at the top", () => {
  // Given
  const item = WORK_ITEM_DETAILS["w-6"]!;
  const view = render(<AgentChat item={item} />);
  const scroller = screen.getByTestId("work-item-output-scroll");
  // jsdom has no layout, so the output's size is given by hand.
  Object.defineProperty(scroller, "scrollHeight", { configurable: true, value: 2000 });
  Object.defineProperty(scroller, "clientHeight", { configurable: true, value: 500 });

  // When
  view.rerender(<AgentChat item={{ ...item, chat: [...item.chat] }} />);

  // Then
  expect(scroller.scrollTop).toBe(0);
});

// Went Build, Review, then back to Build; its second Build agent was handed in by Review.
const BUILD_AGAIN = WORK_ITEM_DETAILS["w-1"]!;

test("Given a chat that starts from a handoff When shown Then the HandoffBox names its station and time, with the summary, outcome and each earlier agent", () => {
  // Given
  const item = BUILD_AGAIN;

  // When
  render(<AgentChat item={item} />);

  // Then
  const box = within(screen.getByTestId("work-item-handoff"));
  expect(box.getByTestId("handoff-label").textContent).toBe("Handoff from Review · 10:30");
  expect(box.getByTestId("handoff-text").textContent).toBe("The dialog works, but nothing tests it. Add a test for confirm and one for cancel.");
  expect(box.getByTestId("handoff-outcome").textContent).toBe("Outcome: changes");
  expect(box.getAllByTestId("handoff-earlier").map((line) => line.textContent)).toEqual([
    "Build (1): added the dialog",
    "Review (1): asked for tests",
  ]);
});

test("Given a chat that starts from a handoff When shown Then its link opens the previous agent's chat", () => {
  // Given
  const item = BUILD_AGAIN;

  // When
  render(<AgentChat item={item} />);

  // Then
  const link = screen.getByTestId("handoff-open");
  expect(link.textContent).toBe("Open Review");
  expect(link.getAttribute("href")).toBe("#work-item/w-1/agent=review");
});

test("Given a chat without a handoff entry When shown Then it shows no HandoffBox", () => {
  // Given
  const item = WORK_ITEM_DETAILS["w-13"]!;

  // When
  render(<AgentChat item={item} />);

  // Then
  expect(screen.queryByTestId("work-item-handoff")).toBeNull();
});

test("Given a station with two agents When the newest one's chat shows Then its title carries its number", () => {
  // Given
  const item = BUILD_AGAIN;

  // When
  render(<AgentChat item={item} />);

  // Then
  expect(screen.getByTestId("agent-title").textContent).toBe("Build (2)");
});

test("Given a station with one agent When its chat shows Then its title is the station alone", () => {
  // Given
  const item = WORK_ITEM_DETAILS["w-13"]!;

  // When
  render(<AgentChat item={item} />);

  // Then
  expect(screen.getByTestId("agent-title").textContent).toBe("Build");
});

test("Given an earlier agent with its own chat When it is shown Then the page names it and shows its entries and status", () => {
  // Given
  const item = BUILD_AGAIN;
  const build1 = item.agents[0]!;
  const chat = [{ kind: "message", text: "Built the first version." } as const];

  // When
  render(<AgentChat item={item} agent={build1} chat={chat} />);

  // Then
  expect(screen.getByTestId("agent-title").textContent).toBe("Build (1)");
  expect(screen.getByTestId("work-item-entry-1").textContent).toContain("Built the first version.");
  expect(screen.getByTestId("agent-sub").textContent).toContain("finished");
});

test("Given a chat ending in a replied event When shown Then its last entry reads the line with its time", () => {
  // Given
  const base = WORK_ITEM_DETAILS["w-6"]!;
  const item = { ...base, chat: [...base.chat, { kind: "event", event: "replied", pr: 12, text: "Replied on PR #12", label: "14:30" } as const] };

  // When
  render(<AgentChat item={item} />);

  // Then
  expect(screen.getByTestId(`work-item-entry-${item.chat.length}`).textContent).toBe("14:30Replied on PR #12");
});

test("Given the current agent waits for the person's reply When its chat shows Then it offers Send", () => {
  // Given
  const item = WORK_ITEM_DETAILS["w-15"]!;

  // When
  render(<AgentChat item={item} onReply={() => Promise.resolve(null)} />);

  // Then
  expect(screen.queryByRole("button", { name: "Send" })).not.toBeNull();
});

test("Given the work item is held on GitHub after its agent finished When its chat shows Then it offers no Send", () => {
  // Given
  const item = { ...WORK_ITEM_DETAILS["w-15"]!, waitingOnGitHub: true };

  // When
  render(<AgentChat item={item} onReply={() => Promise.resolve(null)} />);

  // Then
  expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
});

test("Given a codex run with model gpt-5 When its chat shows Then its first line reads Codex · gpt-5", () => {
  // Given
  const base = WORK_ITEM_DETAILS["w-13"]!;
  const item = { ...base, chat: [{ kind: "provider", text: "Codex · gpt-5" } as const, ...base.chat] };

  // When
  render(<AgentChat item={item} />);

  // Then
  const first = screen.getByTestId("work-item-output").firstElementChild;
  expect([first?.getAttribute("data-testid"), first?.textContent]).toEqual(["agent-provider", "Codex · gpt-5"]);
});

test("Given a claude run When its chat shows Then it has no Codex line", () => {
  // Given
  const item = WORK_ITEM_DETAILS["w-13"]!;

  // When
  render(<AgentChat item={item} />);

  // Then
  expect(screen.queryByTestId("agent-provider")).toBeNull();
});

test("Given a codex run's report When its chat shows Then the progress sentence appears without a tool row", () => {
  // Given
  const base = WORK_ITEM_DETAILS["w-13"]!;
  const item = { ...base, chat: [{ kind: "report", text: "Reading the code." } as const] };

  // When
  render(<AgentChat item={item} />);

  // Then
  const output = screen.getByTestId("work-item-output");
  expect([within(output).getByText("Reading the code.").className, output.querySelector(".ch-tools")]).toEqual([
    "ch-report",
    null,
  ]);
});

test("Given a work item without a repo When its chat is shown Then the header says no repo is chosen yet and links nothing", () => {
  // Given
  const item = { ...WORK_ITEM_DETAILS["w-13"]!, repo: "" };

  // When
  render(<AgentChat item={item} />);

  // Then
  const sub = screen.getByTestId("agent-sub");
  expect(within(sub).getByTestId("work-item-no-repo").textContent).toBe("No repo chosen yet");
  expect(sub.querySelector("a")).toBeNull();
});

test("Given a work item without a GitHub issue whose repo was chosen When its chat is shown Then the header names the repo and links nothing", () => {
  // Given
  const item = { ...WORK_ITEM_DETAILS["w-13"]!, repo: "acme/other", issue: 0 };

  // When
  render(<AgentChat item={item} />);

  // Then
  const sub = screen.getByTestId("agent-sub");
  expect(within(sub).getByTestId("work-item-no-repo").textContent).toBe("acme/other");
  expect(sub.querySelector("a")).toBeNull();
});
