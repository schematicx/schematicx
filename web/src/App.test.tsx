import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { App } from "./App";

test("Given the empty app When it renders Then its main element is there", () => {
  // Given
  const app = <App />;

  // When
  render(app);

  // Then
  expect(screen.getByTestId("app")).toBeTruthy();
});
