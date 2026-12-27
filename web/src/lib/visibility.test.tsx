import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { usePageVisible } from "./visibility";
import { showPage, hidePage } from "../test/visibility";

afterEach(() => {
  cleanup();
  showPage();
});

test("Given a shown page When the hook renders Then the page reads as visible", () => {
  // Given
  showPage();

  // When
  const { result } = renderHook(() => usePageVisible());

  // Then
  expect(result.current).toBe(true);
});

test("Given a shown page When its tab is hidden Then the page reads as not visible", () => {
  // Given
  const { result } = renderHook(() => usePageVisible());

  // When
  act(() => hidePage());

  // Then
  expect(result.current).toBe(false);
});

test("Given a hidden page When its tab is shown again Then the page reads as visible", () => {
  // Given
  hidePage();
  const { result } = renderHook(() => usePageVisible());

  // When
  act(() => showPage());

  // Then
  expect(result.current).toBe(true);
});
