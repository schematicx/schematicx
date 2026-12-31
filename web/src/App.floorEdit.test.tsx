import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { App } from "./App";
import { fakeApi } from "./fixtures/fakeApi";
import { parseRoute } from "./router";

afterEach(() => {
  cleanup();
  localStorage.clear();
  window.location.hash = "";
});

// Core's floor of the old world in edit mode, as the demo page's state opens it.
async function editOldCore() {
  const hash = "#overview/factory=core";
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash), ["overview"], { overviewWorld: "old" })} />);
  fireEvent.click(await screen.findByTestId("edit-floor"));
  await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-add").disabled).toBe(false));
}

async function changeReviewsMaxVisits() {
  fireEvent.click(screen.getByTestId("station-review"));
  fireEvent.change(await screen.findByTestId("fe-max_visits"), { target: { value: "4" } });
  await waitFor(() => expect(screen.getByTestId<HTMLButtonElement>("fe-open-pr").disabled).toBe(false));
}

describe("a floor's editor in the app", () => {
  it("Given core's floor in edit mode with a station added When the problems are opened Then they list the added station's missing next", async () => {
    // Given
    await editOldCore();
    fireEvent.click(screen.getByTestId("fe-add"));
    fireEvent.click(await screen.findByTestId("station-panel-close"));

    // When
    fireEvent.click(await screen.findByTestId("fe-problems"));

    // Then
    const menu = await screen.findByTestId("fe-problems-menu");
    expect([screen.getByTestId("fe-problems").textContent, menu.textContent]).toEqual(["1 error ⌄", "station-1no-next: required key is missing"]);
  });

  it("Given core's edit pull request already open When another edit is sent Then the refusal shows the server's reason", async () => {
    // Given
    await editOldCore();
    await changeReviewsMaxVisits();
    fireEvent.click(screen.getByTestId("fe-open-pr"));
    await screen.findByTestId("fe-pending");
    fireEvent.click(screen.getByTestId("edit-floor"));
    await changeReviewsMaxVisits();

    // When
    fireEvent.click(screen.getByTestId("fe-open-pr"));

    // Then
    const message = await screen.findByTestId("fe-refusal-message");
    expect(message.textContent).toBe(
      "the factory 'core' has an open edit pull request: #13 https://github.com/acmecorp/factory-definitions/pull/13; merge or close it first",
    );
  });

  it("Given core's floor in edit mode When review's station panel is opened Then its selects and exit names are named", async () => {
    // Given
    await editOldCore();

    // When
    fireEvent.click(screen.getByTestId("station-review"));
    await screen.findByTestId("fe-properties");

    // Then
    const named = [
      screen.getByRole("combobox", { name: "provider" }),
      screen.getByRole("combobox", { name: "Next station on pass" }),
      screen.getByRole("combobox", { name: "Next station on changes" }),
    ].map((el) => el.dataset["testid"]);
    const outcomes = screen.getAllByRole("textbox", { name: "Outcome name" }).map((el) => el.dataset["testid"]);
    expect([named, outcomes]).toEqual([
      ["fe-provider", "fe-next-pass", "fe-next-changes"],
      ["fe-outcome-pass", "fe-outcome-changes"],
    ]);
  });

  it("Given review's station panel When its prompt is edited Then the prompt's text box is named", async () => {
    // Given
    await editOldCore();
    fireEvent.click(screen.getByTestId("station-review"));

    // When
    fireEvent.click(await screen.findByTestId("fe-prompt-edit"));

    // Then
    expect(screen.getByRole("textbox", { name: "Prompt" }).dataset["testid"]).toBe("fe-prompt-text");
  });

  it("Given review's station panel When the Raw tab is opened Then the file's text box is named", async () => {
    // Given
    await editOldCore();
    fireEvent.click(screen.getByTestId("station-review"));

    // When
    fireEvent.click(await screen.findByTestId("fe-tab-raw"));

    // Then
    expect(screen.getByRole("textbox", { name: "Station file" }).dataset["testid"]).toBe("fe-raw");
  });

  it("Given core's floor in edit mode When the wait station spec_review is opened Then its waits_for select is named", async () => {
    // Given
    await editOldCore();

    // When
    fireEvent.click(screen.getByTestId("station-spec_review"));
    await screen.findByTestId("fe-properties");

    // Then
    expect(screen.getByRole("combobox", { name: "waits_for" }).dataset["testid"]).toBe("fe-waits_for");
  });
});
