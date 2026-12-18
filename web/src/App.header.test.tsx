import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { App } from "./App";
import { fakeApi } from "./fixtures/fakeApi";
import { pageTheme, ThemeController } from "./lib/theme";
import { parseRoute } from "./router";

beforeEach(() => pageTheme().set("dark"));
afterEach(() => {
  cleanup();
  window.location.hash = "";
  localStorage.clear();
});

// Opens `hash` against the fixtures' server, whose w-1 went Build, Review, then back to Build.
function renderFixtures(hash: string) {
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash))} />);
}

const crumbTexts = () => [...screen.getByTestId("breadcrumb").querySelectorAll(".crumb")].map((crumb) => crumb.textContent);

describe("the breadcrumb", () => {
  it("Given Build (2)'s chat When it shows Then the breadcrumb reads Work items › the work item › Build (2), with Build (1) aside", async () => {
    // Given
    const hash = "#work-item/w-1/agent=build-2";

    // When
    renderFixtures(hash);

    // Then
    await screen.findByTestId("agent-title");
    expect(crumbTexts()).toEqual(["Work items", "#48 Warn before deleting a project", "Build (2)", "Build (1) ›"]);
  });

  it("Given Build (2)'s chat When the other agent's link is clicked Then Build (1)'s chat address opens", async () => {
    // Given
    renderFixtures("#work-item/w-1/agent=build-2");

    // When
    fireEvent.click(await screen.findByTestId("agent-other"));

    // Then
    expect(window.location.hash).toBe("#work-item/w-1/agent=build-1");
  });

  it("Given an agent's chat When the work item's crumb is clicked Then the work item's page shows", async () => {
    // Given
    renderFixtures("#work-item/w-1/agent=build-2");
    const crumb = within(await screen.findByTestId("breadcrumb")).getByTestId("crumb-work-item");

    // When
    fireEvent.click(crumb);

    // Then
    expect(window.location.hash).toBe("#work-item/w-1");
    expect(await screen.findByTestId("page-work-item")).toBeTruthy();
  });

  it("Given an address with no work item When it opens Then the breadcrumb reads Work items › Not found", async () => {
    // Given
    const hash = "#work-item/w-999";

    // When
    renderFixtures(hash);

    // Then
    await screen.findByTestId("work-item-not-found");
    expect(crumbTexts()).toEqual(["Work items", "Not found"]);
  });
});

describe("the top bar", () => {
  it.each([
    ["#issues", "Issues"],
    ["#prs", "Pull requests"],
    ["#activity", "Activity"],
    ["#inbox", "Inbox"],
    ["#work-items", "Work items"],
  ])("Given %s When it opens Then the top bar holds the page's title, %s", async (hash, title) => {
    // Given
    const address = hash;

    // When
    renderFixtures(address);

    // Then
    expect((await screen.findByTestId("top-bar")).textContent).toBe(title);
  });

  it("Given a work item's page When it opens Then the breadcrumb takes the top bar's place", async () => {
    // Given
    const hash = "#work-item/w-1";

    // When
    renderFixtures(hash);

    // Then
    await screen.findByTestId("breadcrumb");
    expect(screen.queryByTestId("top-bar")).toBeNull();
  });
});

describe("the account menu", () => {
  it("Given the dark appearance When Light is chosen in the sidebar's account menu Then the page is light and stays light after a reload", async () => {
    // Given
    renderFixtures("#work-items");
    fireEvent.click(await screen.findByRole("button", { name: "Account menu" }));

    // When
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Light/ }));

    // Then
    expect(document.documentElement.dataset.theme).toBe("light");
    cleanup();
    document.documentElement.removeAttribute("data-theme");
    new ThemeController(localStorage, window.matchMedia("(prefers-color-scheme: light)"), document.documentElement).start();
    expect(document.documentElement.dataset.theme).toBe("light");
  });

  it("Given the light appearance When Dark is chosen in the sidebar's account menu Then the page is dark and stays dark after a reload", async () => {
    // Given
    pageTheme().set("light");
    renderFixtures("#work-items");
    fireEvent.click(await screen.findByRole("button", { name: "Account menu" }));

    // When
    fireEvent.click(screen.getByRole("menuitemradio", { name: /Dark/ }));

    // Then
    expect(document.documentElement.dataset.theme).toBe("dark");
    cleanup();
    document.documentElement.removeAttribute("data-theme");
    new ThemeController(localStorage, window.matchMedia("(prefers-color-scheme: light)"), document.documentElement).start();
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe("dark"));
  });
});

describe("the sidebar header", () => {
  it("Given the fixtures' repositories, all of acme When the app opens Then the sidebar names the organisation acme", async () => {
    // Given
    const hash = "#work-items";

    // When
    renderFixtures(hash);

    // Then
    expect((await screen.findByTestId("sidebar-org")).textContent).toBe("acme");
  });
});
