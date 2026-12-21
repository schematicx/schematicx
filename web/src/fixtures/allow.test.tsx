import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { parseRoute } from "../router";
import { AllowFixture, allowFixtureState } from "./allow";

afterEach(cleanup);

test("Given the fixtures page When #allow/state=custom-expiry opens Then the card counts 45 days from the fixture clock", () => {
  // Given the custom-expiry state's address
  const state = allowFixtureState(parseRoute("#allow/state=custom-expiry"));

  // When its state is drawn
  render(<AllowFixture state={state!} />);

  // Then 45 days from 2 Nov ends on 17 Dec
  expect(screen.getByTestId("allow-custom-days")).toBeTruthy();
  expect(screen.getAllByText("until 17 Dec")).not.toHaveLength(0);
});

test.each([
  ["#allow", "none"],
  ["#allow/state=adding", "adding"],
  ["#allow/state=nope", null],
  ["#allow/request=r-1", null],
  ["#token", null],
])("Given the address %s When the fixtures page reads it Then the Allow state is %s", (hash, want) => {
  // Given the address
  const route = parseRoute(hash);

  // When the fixtures page reads it
  const state = allowFixtureState(route);

  // Then it names that state, or none for a live request, an unknown state and other pages
  expect(state).toBe(want);
});
