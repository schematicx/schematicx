import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { fakeApi } from "./fixtures/fakeApi";
import { parseRoute } from "./router";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
  window.location.hash = "";
});

// The old world on every page, as the compare's #overview has it; its server answers work item C-118's page.
async function mountWorld() {
  render(<App api={fakeApi(parseRoute("#work-item/C-118"), [], { overviewWorld: "old" })} />);
  await screen.findByTestId("inbox-tile-count");
  await settle();
}

// The page the hash names has its content.
async function settle() {
  const hash = window.location.hash;
  if (hash.startsWith("#work-item")) await waitFor(() => expect(document.querySelector(".ticket-head-title")).not.toBeNull());
  else if (hash.startsWith("#overview/factory=")) await screen.findByTestId("fe-map");
  else if (hash.startsWith("#overview")) await screen.findByTestId("building");
  else if (hash.startsWith("#issues")) await screen.findByTestId("page-issues");
}

const currentNavRows = () => [...document.querySelectorAll('.nav-row[aria-current="true"], .inbox-tile[aria-current="true"]')];

describe("the floors", () => {

  describe("the sidebar search", () => {
    const searchInput = () => screen.getByTestId("search-input") as HTMLInputElement;
    const search = (text: string) => fireEvent.change(searchInput(), { target: { value: text } });

    it("Given mini typed into the search When the minimal floor result is clicked Then minimal's map shows with Overview the current nav row and the field is empty", async () => {
      // Given
      await mountWorld();
      search("mini");

      // When
      fireEvent.click(screen.getByTestId("search-result-floor-minimal"));
      await settle();

      // Then
      expect(screen.getByTestId("page-overview")).toBeTruthy();
      expect(screen.queryByTestId("building")).toBeNull();
      expect(screen.getByTestId("page-bar").textContent).toBe("minimal");
      expect(currentNavRows().map((row) => row.getAttribute("data-testid"))).toEqual(["nav-overview"]);
      expect(searchInput().value).toBe("");
    });

    it("Given the building and #118 typed into the search When ticket 118's result is clicked Then its ticket page shows and the field is empty", async () => {
      // Given
      window.location.hash = "#overview";
      await mountWorld();
      search("#118");

      // When
      fireEvent.click(screen.getByTestId("search-result-C-118"));
      await settle();

      // Then
      expect(document.querySelector(".ticket-head-title")?.textContent).toBe("C-118 Prorate seat changes mid-cycle");
      expect(screen.queryByTestId("building")).toBeNull();
      expect(searchInput().value).toBe("");
    });

    it("Given the floors When zzz is typed into the search Then the list shows Nothing matches and no result rows", async () => {
      // Given
      await mountWorld();

      // When
      search("zzz");

      // Then
      const results = screen.getByTestId("search-results");
      expect(within(results).getByTestId("search-empty").textContent).toBe("Nothing matches");
      expect(within(results).queryAllByTestId(/^search-result-/)).toEqual([]);
    });

    it("Given the building and minimal typed into the search When Enter is pressed Then minimal's map shows and the field is empty", async () => {
      // Given
      window.location.hash = "#overview";
      await mountWorld();
      search("minimal");

      // When
      fireEvent.keyDown(searchInput(), { key: "Enter" });
      await settle();

      // Then
      expect(screen.queryByTestId("building")).toBeNull();
      expect(screen.getByTestId("page-bar").textContent).toBe("minimal");
      expect(searchInput().value).toBe("");
    });

    it("Given the building and ticket 118's title typed into the search When Enter is pressed Then its ticket page shows and the field is empty", async () => {
      // Given
      window.location.hash = "#overview";
      await mountWorld();
      search("Prorate seat changes mid-cycle");

      // When
      fireEvent.keyDown(searchInput(), { key: "Enter" });
      await settle();

      // Then
      expect(document.querySelector(".ticket-head-title")?.textContent).toBe("C-118 Prorate seat changes mid-cycle");
      expect(searchInput().value).toBe("");
    });

    it("Given the building and zzz typed into the search When Enter is pressed Then the building still shows and the route only carries the typed text", async () => {
      // Given
      window.location.hash = "#overview";
      await mountWorld();
      search("zzz");

      // When
      fireEvent.keyDown(searchInput(), { key: "Enter" });
      await settle();

      // Then
      expect(screen.getByTestId("building")).toBeTruthy();
      expect(window.location.hash).toBe("#overview/find=zzz");
      expect(screen.getByTestId("search-empty").textContent).toBe("Nothing matches");
    });

    it("Given a focused search holding mini When Esc is pressed Then the field is empty, unfocused and shows no results", async () => {
      // Given
      await mountWorld();
      act(() => searchInput().focus());
      search("mini");

      // When
      fireEvent.keyDown(searchInput(), { key: "Escape" });

      // Then
      expect(searchInput().value).toBe("");
      expect(document.activeElement).not.toBe(searchInput());
      expect(screen.queryByTestId("search-results")).toBeNull();
    });

    const resultIds = () => within(screen.getByTestId("search-results")).queryAllByTestId(/^search-result-/).map((r) => r.getAttribute("data-testid"));

    it("Given the route #overview/find=co When the app loads Then the field holds co and the results show the core floor, then tickets 55, 121 and 9", async () => {
      // Given
      window.location.hash = "#overview/find=co";

      // When
      await mountWorld();

      // Then
      expect(searchInput().value).toBe("co");
      expect(resultIds()).toEqual(["search-result-floor-core", "search-result-B-55", "search-result-C-121", "search-result-M-9"]);
    });

    it("Given the route #overview/find=%2314 When the app loads Then the results show tickets 140 and 14", async () => {
      // Given
      window.location.hash = "#overview/find=%2314";

      // When
      await mountWorld();

      // Then
      expect(searchInput().value).toBe("#14");
      expect(resultIds()).toEqual(["search-result-C-140", "search-result-M-14"]);
    });

    it("Given the building When co is typed into the search Then the hash carries find=co and no history entry is added", async () => {
      // Given
      window.location.hash = "#overview";
      await mountWorld();
      const entries = window.history.length;

      // When
      search("co");

      // Then
      expect(window.location.hash).toBe("#overview/find=co");
      expect(window.history.length).toBe(entries);
    });

    it("Given no route and #14 typed into the search When looked at Then the hash is #find=%2314", async () => {
      // Given
      await mountWorld();

      // When
      search("#14");

      // Then
      expect(window.location.hash).toBe("#find=%2314");
    });

    it("Given the route #overview/find=co When the field is emptied Then the hash is #overview with no find segment", async () => {
      // Given
      window.location.hash = "#overview/find=co";
      await mountWorld();

      // When
      search("");

      // Then
      expect(window.location.hash).toBe("#overview");
    });

    it("Given the route #overview/find=co with the field focused When Esc is pressed Then the hash has no find segment", async () => {
      // Given
      window.location.hash = "#overview/find=co";
      await mountWorld();
      act(() => searchInput().focus());

      // When
      fireEvent.keyDown(searchInput(), { key: "Escape" });

      // Then
      expect(window.location.hash).toBe("#overview");
    });

    it("Given the route #overview/find=mini When the minimal floor result is clicked Then the hash names minimal's map with no find segment", async () => {
      // Given
      window.location.hash = "#overview/find=mini";
      await mountWorld();

      // When
      fireEvent.click(screen.getByTestId("search-result-floor-minimal"));
      await settle();

      // Then
      expect(window.location.hash).toBe("#overview/factory=minimal");
    });

    it("Given the route #overview/find=%23118 When ticket 118's result is clicked Then its page shows and the hash has no find segment", async () => {
      // Given
      window.location.hash = "#overview/find=%23118";
      await mountWorld();

      // When
      fireEvent.click(screen.getByTestId("search-result-C-118"));
      await settle();

      // Then
      expect(document.querySelector(".ticket-head-title")?.textContent).toBe("C-118 Prorate seat changes mid-cycle");
      expect(window.location.hash).not.toContain("find=");
    });

    it("Given the route #work-item/C-118/find=co When the app loads Then ticket 118's page shows with co in the field", async () => {
      // Given
      window.location.hash = "#work-item/C-118/find=co";

      // When
      await mountWorld();
      await settle();

      // Then
      expect(document.querySelector(".ticket-head-title")?.textContent).toBe("C-118 Prorate seat changes mid-cycle");
      expect(searchInput().value).toBe("co");
    });

    it("Given the route #issues/state=fail/find=co When the app loads Then the Issues page shows Status: Failed with ticket 39", async () => {
      // Given
      window.location.hash = "#issues/state=fail/find=co";

      // When
      await mountWorld();

      // Then
      expect(screen.getByTestId("page-issues")).toBeTruthy();
      expect(screen.getByTestId("issues-status").getAttribute("aria-label")).toBe("Status: Failed");
      expect(screen.queryByTestId("issue-row-core-C-39")).not.toBeNull();
    });

    it("Given the route #overview/factory=core/find=co When the app loads Then core's map shows", async () => {
      // Given
      window.location.hash = "#overview/factory=core/find=co";

      // When
      await mountWorld();

      // Then
      expect(screen.getByTestId("page-bar").textContent).toBe("core");
    });

    const shortcuts: { name: string; modifier: { metaKey?: boolean; ctrlKey?: boolean } }[] = [
      { name: "Meta+K", modifier: { metaKey: true } },
      { name: "Ctrl+K", modifier: { ctrlKey: true } },
    ];

    it.each(shortcuts)("Given a search holding core and focus in the Issues search When $name is pressed Then the sidebar search is focused with all its text selected", async ({ modifier }) => {
      // Given
      await mountWorld();
      search("core");
      fireEvent.click(screen.getByTestId("nav-issues"));
      const issuesSearch = screen.getByTestId("issues-search");
      act(() => issuesSearch.focus());

      // When
      fireEvent.keyDown(issuesSearch, { key: "k", ...modifier });

      // Then
      expect(document.activeElement).toBe(searchInput());
      expect([searchInput().selectionStart, searchInput().selectionEnd]).toEqual([0, 4]);
    });

    it("Given focus in the Issues search When a plain k is pressed Then focus stays in the Issues search", async () => {
      // Given
      await mountWorld();
      fireEvent.click(screen.getByTestId("nav-issues"));
      const issuesSearch = screen.getByTestId("issues-search");
      act(() => issuesSearch.focus());

      // When
      fireEvent.keyDown(issuesSearch, { key: "k" });

      // Then
      expect(document.activeElement).toBe(issuesSearch);
    });
  });
});
