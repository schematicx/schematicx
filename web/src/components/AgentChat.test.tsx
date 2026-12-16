import { cleanup, render, screen } from "@testing-library/react";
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
