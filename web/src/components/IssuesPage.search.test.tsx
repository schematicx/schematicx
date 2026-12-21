import { cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { rowIds, show, ticket, type } from "./IssuesPage.testkit";

afterEach(cleanup);

describe("IssuesPage", () => {
  describe("search", () => {
    const NEED = [ticket(11, "needs-input", { title: "Fix login" }), ticket(12, "needs-input", { title: "Add export" }), ticket(13, "failed", { title: "Fix logout" })];

    it("Given needs-input tickets When searching by title Then only the matching rows in the state are listed", () => {
      // Given
      show(NEED);

      // When
      type("FIX");

      // Then
      expect(rowIds()).toEqual(["issue-row-core-t11"]);
    });

    it("Given needs-input tickets When searching by number with a leading hash Then that ticket is listed", () => {
      // Given
      show(NEED);

      // When
      type("#12");

      // Then
      expect(rowIds()).toEqual(["issue-row-core-t12"]);
    });

    it("Given a match that sits in another state When searching Then it is not listed and the empty message names the state", () => {
      // Given
      show(NEED);

      // When
      type("logout");

      // Then
      expect(screen.getByTestId("issues-empty").textContent).toBe("No work items match “logout”in Needs you");
    });

    it("Given a query with no match When the query is cleared Then the rows return", () => {
      // Given
      show(NEED);
      type("zzz");

      // When
      type("");

      // Then
      expect(rowIds()).toEqual(["issue-row-core-t11", "issue-row-core-t12"]);
    });

    it("Given a query from the route When rendered Then the field holds it and the list is filtered", () => {
      // When
      show(NEED, "need", () => {}, () => {}, "export");

      // Then
      expect([screen.getByTestId<HTMLInputElement>("issues-search").value, rowIds()]).toEqual(["export", ["issue-row-core-t12"]]);
    });

    it("Given nothing focused When / is pressed Then the search field is focused", () => {
      // Given
      show(NEED);

      // When
      fireEvent.keyDown(document.body, { key: "/" });

      // Then
      expect(document.activeElement).toBe(screen.getByTestId("issues-search"));
    });

    it("Given focus on the body When / is pressed Then the key's default is prevented so no / is typed", () => {
      // Given
      show(NEED);

      // When
      const typed = fireEvent.keyDown(document.body, { key: "/" });

      // Then
      expect([typed, screen.getByTestId<HTMLInputElement>("issues-search").value]).toEqual([false, ""]);
    });

    it("Given focus in the search field When / is pressed Then the key keeps its default so / is typed", () => {
      // Given
      show(NEED);
      const search = screen.getByTestId("issues-search");
      search.focus();

      // When
      const typed = fireEvent.keyDown(search, { key: "/" });

      // Then
      expect([typed, document.activeElement === search]).toEqual([true, true]);
    });

    it("Given another input focused When / is pressed Then the search field is not focused", () => {
      // Given
      show(NEED);
      const other = document.createElement("input");
      document.body.appendChild(other);
      other.focus();

      // When
      fireEvent.keyDown(other, { key: "/" });

      // Then
      expect(document.activeElement).toBe(other);
      other.remove();
    });
  });

  describe("search shortcut while typing", () => {
    const NEED = [ticket(11, "needs-input")];
    const slash = (target: Element) => fireEvent.keyDown(target, { key: "/" });

    it("Given a textarea focused When / is pressed Then the search field is not focused", () => {
      // Given
      show(NEED);
      const area = document.body.appendChild(document.createElement("textarea"));
      area.focus();

      // When
      slash(area);

      // Then
      expect(document.activeElement).toBe(area);
      area.remove();
    });

    it("Given a contenteditable element focused When / is pressed Then the search field is not focused", () => {
      // Given
      show(NEED);
      const editor = document.body.appendChild(document.createElement("div"));
      editor.setAttribute("contenteditable", "true");
      editor.tabIndex = 0;
      editor.focus();

      // When
      slash(editor);

      // Then
      expect(document.activeElement).toBe(editor);
      editor.remove();
    });

    it("Given a focused element that is not an HTML element When / is pressed Then the search field is focused", () => {
      // Given
      show(NEED);
      const svg = document.body.appendChild(document.createElementNS("http://www.w3.org/2000/svg", "svg"));
      svg.setAttribute("tabindex", "0");
      svg.focus();

      // When
      slash(svg);

      // Then
      expect(document.activeElement).toBe(screen.getByTestId("issues-search"));
      svg.remove();
    });
  });

  describe("Escape with the menus closed", () => {
    it.each([["issues-sort"], ["issues-station"], ["issues-floor"], ["issues-status"]])("Given the closed menu %s When Escape is pressed on it Then the event still reaches the document", (id) => {
      // Given
      show([ticket(1, "needs-input")]);
      const outer = vi.fn();
      document.addEventListener("keydown", outer);

      // When
      fireEvent.keyDown(screen.getByTestId(id), { key: "Escape" });

      // Then
      document.removeEventListener("keydown", outer);
      expect(outer).toHaveBeenCalledTimes(1);
    });
  });

  describe("sort button label", () => {
    it("Given the default sort When rendered Then the ⇅ button is named Sort: Longest waiting", () => {
      // When
      show([ticket(1, "needs-input")]);

      // Then
      expect(screen.getByRole("button", { name: "Sort: Longest waiting" })).toBe(screen.getByTestId("issues-sort"));
    });

    it("Given Done with no sort chosen When rendered Then the ⇅ button is named Sort: Newest", () => {
      // When
      show([ticket(1, "done")], "done");

      // Then
      expect(screen.getByRole("button", { name: "Sort: Newest" })).toBe(screen.getByTestId("issues-sort"));
    });

    it("Given the default sort When rendered Then the ⇅ button shows only the icon", () => {
      // When
      show([ticket(1, "needs-input")]);

      // Then
      expect(screen.getByTestId("issues-sort").textContent).toBe("⇅");
    });

    it("Given the open sort menu When Number is chosen Then the ⇅ button is named Sort: Number", () => {
      // Given
      show([ticket(1, "needs-input")]);
      fireEvent.click(screen.getByTestId("issues-sort"));

      // When
      fireEvent.click(screen.getByTestId("issues-sort-number"));

      // Then
      expect(screen.getByRole("button", { name: "Sort: Number" })).toBe(screen.getByTestId("issues-sort"));
    });
  });

  describe("sort menu", () => {
    const SET = [ticket(1, "needs-input", { since: 300 }), ticket(2, "needs-input", { since: 100 }), ticket(3, "needs-input", { since: 200 })];
    const openMenu = () => fireEvent.click(screen.getByTestId("issues-sort"));

    it("Given the page When rendered Then the sort menu is closed", () => {
      // When
      show(SET);

      // Then
      expect(screen.queryByTestId("issues-sort-menu")).toBeNull();
    });

    it("Given the closed menu When the Sort button is clicked Then the menu lists the three options", () => {
      // Given
      show(SET);

      // When
      openMenu();

      // Then
      const labels = ["waiting", "recent", "number"].map((k) => screen.getByTestId(`issues-sort-label-${k}`).textContent);
      expect(labels).toEqual(["Longest waiting", "Newest", "Number"]);
    });

    it.each([
      ["need", "waiting"],
      ["fail", "waiting"],
      ["run", "waiting"],
      ["done", "recent"],
    ] as const)("Given the %s status and no sort chosen When the menu is opened Then only %s is checked", (pill, key) => {
      // Given
      show([], pill);

      // When
      openMenu();

      // Then
      const checked = ["waiting", "recent", "number"].filter((k) => screen.getByTestId(`issues-sort-${k}`).getAttribute("aria-checked") === "true");
      expect(checked).toEqual([key]);
    });

    it.each([
      ["recent", ["issue-row-core-t1", "issue-row-core-t3", "issue-row-core-t2"]],
      ["number", ["issue-row-core-t3", "issue-row-core-t2", "issue-row-core-t1"]],
      ["waiting", ["issue-row-core-t2", "issue-row-core-t3", "issue-row-core-t1"]],
    ] as const)("Given the open menu When %s is chosen Then the menu closes and the rows are in that order", (key, expected) => {
      // Given
      show(SET);
      openMenu();

      // When
      fireEvent.click(screen.getByTestId(`issues-sort-${key}`));

      // Then
      expect([screen.queryByTestId("issues-sort-menu"), rowIds()]).toEqual([null, expected]);
    });

    it("Given the open menu When Escape is pressed Then the menu closes", () => {
      // Given
      show(SET);
      openMenu();

      // When
      fireEvent.keyDown(screen.getByTestId("issues-sort-menu"), { key: "Escape" });

      // Then
      expect(screen.queryByTestId("issues-sort-menu")).toBeNull();
    });

    it("Given the open menu with focus on the body When Escape is pressed Then the menu closes", () => {
      // Given
      show(SET);
      openMenu();
      if (document.activeElement instanceof HTMLElement) document.activeElement.blur();

      // When
      fireEvent.keyDown(document.body, { key: "Escape" });

      // Then
      expect(screen.queryByTestId("issues-sort-menu")).toBeNull();
    });

    it("Given the open menu with focus in the search field When Escape is pressed Then the menu closes", () => {
      // Given
      show(SET);
      openMenu();
      const search = screen.getByTestId("issues-search");
      search.focus();

      // When
      fireEvent.keyDown(search, { key: "Escape" });

      // Then
      expect(screen.queryByTestId("issues-sort-menu")).toBeNull();
    });

    it("Given the open menu When Escape is pressed Then the event does not propagate further", () => {
      // Given
      show(SET);
      openMenu();
      const outer = vi.fn();
      document.addEventListener("keydown", outer);

      // When
      fireEvent.keyDown(screen.getByTestId("issues-sort-menu"), { key: "Escape" });

      // Then
      document.removeEventListener("keydown", outer);
      expect(outer).not.toHaveBeenCalled();
    });

    it("Given the open menu When the page outside it is clicked Then the menu closes", () => {
      // Given
      show(SET);
      openMenu();

      // When
      fireEvent.mouseDown(document.body);

      // Then
      expect(screen.queryByTestId("issues-sort-menu")).toBeNull();
    });

    it("Given the open menu When inside it is pressed Then the menu stays open", () => {
      // Given
      show(SET);
      openMenu();

      // When
      fireEvent.mouseDown(screen.getByTestId("issues-sort-menu"));

      // Then
      expect(screen.getByTestId("issues-sort-menu")).toBeTruthy();
    });

    it("Given the open menu with focus on its last item When focus moves to a row outside it Then the menu closes", () => {
      // Given
      show(SET);
      openMenu();
      const last = screen.getByTestId("issues-sort-number");
      last.focus();

      // When
      fireEvent.blur(last, { relatedTarget: screen.getByTestId("issue-row-core-t1") });

      // Then
      expect(screen.queryByTestId("issues-sort-menu")).toBeNull();
    });

    it("Given the open menu with focus on the Sort button When focus moves to a menu item Then the menu stays open", () => {
      // Given
      show(SET);
      openMenu();
      const button = screen.getByTestId("issues-sort");
      button.focus();

      // When
      fireEvent.blur(button, { relatedTarget: screen.getByTestId("issues-sort-waiting") });

      // Then
      expect(screen.queryByTestId("issues-sort-menu")).not.toBeNull();
    });

    it("Given 40 done tickets When Number is chosen Then the first page holds the 30 highest numbers", () => {
      // Given
      const done = Array.from({ length: 40 }, (_, i) => ticket(i + 1, "done", { since: 1000 - i }));
      show(done, "done");
      openMenu();

      // When
      fireEvent.click(screen.getByTestId("issues-sort-number"));

      // Then
      expect([rowIds().length, rowIds()[0], rowIds()[29]]).toEqual([30, "issue-row-core-t40", "issue-row-core-t11"]);
    });
  });
});
