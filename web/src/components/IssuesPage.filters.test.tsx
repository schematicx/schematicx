import { cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { floorFromHash, stationFromHash, type IssueFloor } from "../lib/issues";
import type { FactoryWorkItem, WorkItem, WorkItemStatus } from "../issueTypes";
import { buttonName, rowIds, show, showFloors, showRoute, ticket, type } from "./IssuesPage.testkit";

afterEach(cleanup);

describe("IssuesPage", () => {
  describe("station menu", () => {
    const at = (number: number, status: WorkItemStatus, currentStation: string, patch: Partial<WorkItem> = {}) =>
      ticket(number, status, { currentStation, currentTitle: currentStation, title: `WorkItem ${number}`, ...patch });
    const SET = [at(1, "running", "build"), at(2, "running", "build"), at(3, "running", "spec"), at(4, "failed", "build")];
    const openMenu = () => fireEvent.click(screen.getByTestId("issues-station"));
    const text = (id: string) => screen.getByTestId(id).textContent;

    it("Given no station chosen When rendered Then the button reads Station: All and the menu is closed", () => {
      // When
      show(SET, "run");

      // Then
      expect([buttonName("issues-station"), screen.queryByTestId("issues-station-menu")]).toEqual(["Station: All", null]);
    });

    it("Given the Running pill When the menu is opened Then every station is listed in route order with its running count", () => {
      // Given
      show(SET, "run");

      // When
      openMenu();

      // Then
      const rows = ["all", "spec", "build", "merge"].map((k) => [text(`issues-station-label-${k}`), text(`issues-station-count-${k}`)]);
      expect(rows).toEqual([["All stations", "3"], ["Spec", "1"], ["Build", "2"], ["Merge", "0"]]);
    });

    it("Given the open menu When a station is chosen Then the menu closes and only its rows show", () => {
      // Given
      show(SET, "run");
      openMenu();

      // When
      fireEvent.click(screen.getByTestId("issues-station-spec"));

      // Then
      expect([screen.queryByTestId("issues-station-menu"), buttonName("issues-station"), rowIds()]).toEqual([null, "Station: Spec", ["issue-row-core-t3"]]);
    });

    it("Given a chosen station When All is chosen Then every row shows again", () => {
      // Given
      show(SET, "run", () => {}, () => {}, "", "spec");
      openMenu();

      // When
      fireEvent.click(screen.getByTestId("issues-station-all"));

      // Then
      expect(rowIds()).toEqual(["issue-row-core-t1", "issue-row-core-t2", "issue-row-core-t3"]);
    });

    it("Given a chosen station When the menu is opened Then only that option is checked", () => {
      // Given
      show(SET, "run", () => {}, () => {}, "", "build");

      // When
      openMenu();

      // Then
      const checked = ["all", "spec", "build", "merge"].map((k) => screen.getByTestId(`issues-station-${k}`).getAttribute("aria-checked"));
      expect(checked).toEqual(["false", "false", "true", "false"]);
    });

    it("Given a station and a search When both apply Then a row must match both", () => {
      // Given
      show(SET, "run", () => {}, () => {}, "2", "build");

      // Then
      expect(rowIds()).toEqual(["issue-row-core-t2"]);
    });

    it("Given a search with matches When the menu is opened Then the counts ignore the search", () => {
      // Given
      show(SET, "run", () => {}, () => {}, "2");

      // When
      openMenu();

      // Then
      expect(text("issues-station-count-build")).toBe("2");
    });

    it("Given a slug the factory lacks When rendered Then it falls back to All", () => {
      // When
      show(SET, "run", () => {}, () => {}, "", "ghost");

      // Then
      expect([buttonName("issues-station"), rowIds().length]).toEqual(["Station: All", 3]);
    });

    it("Given a station with no rows and no search When rendered Then the empty state names the state and station", () => {
      // When
      show(SET, "run", () => {}, () => {}, "", "merge");

      // Then
      expect([text("issues-empty")]).toEqual(["No work items matchin Running at Merge"]);
    });

    it("Given a station and a search with no match When rendered Then both lines are shown", () => {
      // When
      show(SET, "run", () => {}, () => {}, "zzz", "build");

      // Then
      expect(text("issues-empty")).toBe("No work items match “zzz”in Running at Build");
    });

    it("Given the open menu When Escape is pressed Then the menu closes", () => {
      // Given
      show(SET, "run");
      openMenu();

      // When
      fireEvent.keyDown(screen.getByTestId("issues-station-menu"), { key: "Escape" });

      // Then
      expect(screen.queryByTestId("issues-station-menu")).toBeNull();
    });

    it("Given the open menu When Escape is pressed Then the event does not propagate further", () => {
      // Given
      show(SET, "run");
      openMenu();
      const outer = vi.fn();
      document.addEventListener("keydown", outer);

      // When
      fireEvent.keyDown(screen.getByTestId("issues-station-menu"), { key: "Escape" });

      // Then
      document.removeEventListener("keydown", outer);
      expect(outer).not.toHaveBeenCalled();
    });

    it("Given the open menu When the page outside it is clicked Then the menu closes", () => {
      // Given
      show(SET, "run");
      openMenu();

      // When
      fireEvent.mouseDown(document.body);

      // Then
      expect(screen.queryByTestId("issues-station-menu")).toBeNull();
    });

    it("Given the open menu with focus on the Station button When focus moves to the Status button outside it Then the menu closes", () => {
      // Given
      show(SET, "run");
      openMenu();
      const button = screen.getByTestId("issues-station");
      button.focus();

      // When
      fireEvent.blur(button, { relatedTarget: screen.getByTestId("issues-status") });

      // Then
      expect(screen.queryByTestId("issues-station-menu")).toBeNull();
    });

    it("Given the Station menu open When the Sort button is clicked Then only the Sort menu is open", () => {
      // Given
      show(SET, "run");
      openMenu();

      // When
      fireEvent.click(screen.getByTestId("issues-sort"));

      // Then
      expect([screen.queryByTestId("issues-station-menu"), screen.queryByTestId("issues-sort-menu") !== null]).toEqual([null, true]);
    });

    it("Given the Sort menu open When the Station button is clicked Then only the Station menu is open", () => {
      // Given
      show(SET, "run");
      fireEvent.click(screen.getByTestId("issues-sort"));

      // When
      openMenu();

      // Then
      expect([screen.queryByTestId("issues-sort-menu"), screen.queryByTestId("issues-station-menu") !== null]).toEqual([null, true]);
    });

    it("Given the Station menu open When the Status button is clicked Then only the Status menu is open", () => {
      // Given
      show(SET, "run");
      openMenu();

      // When
      fireEvent.click(screen.getByTestId("issues-status"));

      // Then
      expect([screen.queryByTestId("issues-station-menu"), screen.queryByTestId("issues-status-menu") !== null]).toEqual([null, true]);
    });
  });

  describe("status menu", () => {
    const at = (number: number, status: WorkItemStatus, currentStation: string, patch: Partial<WorkItem> = {}) =>
      ticket(number, status, { currentStation, currentTitle: currentStation, title: `WorkItem ${number}`, ...patch });
    const SET = [
      at(1, "needs-input", "build"),
      at(2, "failed", "build"),
      at(3, "failed", "spec"),
      at(4, "running", "build"),
      at(5, "running", "build"),
      at(6, "done", "build"),
      at(7, "closed", "build"),
      at(8, "done", "spec"),
    ];
    const KEYS = ["need", "fail", "run", "done"] as const;
    const openMenu = () => fireEvent.click(screen.getByTestId("issues-status"));
    const counts = () => KEYS.map((k) => screen.getByTestId(`issues-status-count-${k}`).textContent);

    it("Given the build station chosen When the Status menu is opened Then each count equals the rows that status lists at build", () => {
      // Given
      show(SET, "need", () => {}, () => {}, "", "build");
      const listed: string[] = [];
      for (const key of KEYS) {
        openMenu();
        fireEvent.click(screen.getByTestId(`issues-status-${key}`));
        listed.push(String(rowIds().length));
      }

      // When
      openMenu();

      // Then
      expect(counts()).toEqual(listed);
    });

    it("Given the build station chosen When the Status menu is opened Then the counts are 1, 1, 2 and 2 with Done counted", () => {
      // Given
      show(SET, "need", () => {}, () => {}, "", "build");

      // When
      openMenu();

      // Then
      expect(counts()).toEqual(["1", "1", "2", "2"]);
    });

    it("Given the build station chosen and a search that narrows the list When the Status menu is opened Then its counts match an empty search", () => {
      // Given
      show(SET, "fail", () => {}, () => {}, "", "build");
      openMenu();
      const before = counts();
      fireEvent.click(screen.getByTestId("issues-status-fail"));
      type("zzz");

      // When
      openMenu();

      // Then
      expect([rowIds(), counts()]).toEqual([[], before]);
    });

    it("Given a search that narrows the list When the Station menu is opened Then its counts match an empty search", () => {
      // Given
      show(SET, "fail");
      fireEvent.click(screen.getByTestId("issues-station"));
      const before = ["all", "spec", "build"].map((k) => screen.getByTestId(`issues-station-count-${k}`).textContent);
      fireEvent.click(screen.getByTestId("issues-station-all"));
      type("3");

      // When
      fireEvent.click(screen.getByTestId("issues-station"));

      // Then
      const after = ["all", "spec", "build"].map((k) => screen.getByTestId(`issues-station-count-${k}`).textContent);
      expect([rowIds(), after]).toEqual([["issue-row-core-t3"], before]);
    });

    it("Given the open Status menu When the page outside it is pressed Then the menu closes", () => {
      // Given
      show(SET);
      openMenu();

      // When
      fireEvent.mouseDown(document.body);

      // Then
      expect(screen.queryByTestId("issues-status-menu")).toBeNull();
    });

    it("Given the open Status menu When Escape is pressed Then the menu closes", () => {
      // Given
      show(SET);
      openMenu();

      // When
      fireEvent.keyDown(screen.getByTestId("issues-status-menu"), { key: "Escape" });

      // Then
      expect(screen.queryByTestId("issues-status-menu")).toBeNull();
    });

    it("Given the Status menu open When the Sort button is clicked Then only the Sort menu is open", () => {
      // Given
      show(SET);
      openMenu();

      // When
      fireEvent.click(screen.getByTestId("issues-sort"));

      // Then
      expect([screen.queryByTestId("issues-status-menu"), screen.queryByTestId("issues-sort-menu") !== null]).toEqual([null, true]);
    });
  });

  describe("every floor", () => {
    const FLOORS: IssueFloor[] = [
      { key: "bugs", name: "bugs", stations: [{ name: "triage", title: "Triage", agent: true }, { name: "fix", title: "Fix", agent: true }] },
      { key: "core", name: "core", stations: [{ name: "triage", title: "Triage", agent: true }, { name: "spec", title: "Spec", agent: true }, { name: "build", title: "Build", agent: true }] },
    ];
    const on = (factory: string, number: number, currentStation: string): FactoryWorkItem => ({
      factory,
      workItem: ticket(number, "running", { currentStation, currentTitle: currentStation }),
    });
    // Work item id t1 is on both floors.
    const TICKETS = [on("bugs", 1, "triage"), on("bugs", 2, "fix"), on("core", 1, "triage"), on("core", 3, "build")];
    const openMenu = () => fireEvent.click(screen.getByTestId("issues-station"));
    const text = (id: string) => screen.getByTestId(id).textContent;

    it("Given floors bugs (triage, fix) and core (triage, spec, build) When the Station menu is opened Then it lists triage, fix, spec, build once each in that order", () => {
      // Given
      showFloors(TICKETS, FLOORS, "run");

      // When
      openMenu();

      // Then
      const keys = Array.from(document.querySelectorAll('[data-testid^="issues-station-label-"]')).map((el) => el.getAttribute("data-testid"));
      expect(keys).toEqual(["all", "triage", "fix", "spec", "build"].map((k) => `issues-station-label-${k}`));
    });

    it("Given triage tickets on both floors When triage is chosen Then only those two rows show and the menu counts agree", () => {
      // Given
      showFloors(TICKETS, FLOORS, "run");
      openMenu();

      // When
      fireEvent.click(screen.getByTestId("issues-station-triage"));

      // Then
      openMenu();
      expect([rowIds().sort(), text("issues-station-count-triage"), text("issues-station-count-all")]).toEqual([
        ["issue-row-bugs-t1", "issue-row-core-t1"],
        "2",
        "4",
      ]);
    });

    it("Given tickets of two floors with the same id t1 When the bugs row of t1 is clicked Then bugs' ticket t1 opens", () => {
      // Given
      const onOpen = vi.fn();
      showFloors(TICKETS, FLOORS, "run", onOpen);

      // When
      fireEvent.click(screen.getByTestId("issue-row-bugs-t1"));

      // Then
      expect([rowIds().length, onOpen.mock.calls]).toEqual([4, [["bugs", "t1"]]]);
    });

    it("Given the route #issues/factory=bugs/station=build When loaded Then build applies across every floor and does not narrow to bugs", () => {
      // Given
      const route = "#issues/factory=bugs/station=build";

      // When
      showFloors(TICKETS, FLOORS, "run", () => {}, stationFromHash(route));

      // Then
      expect([buttonName("issues-station"), rowIds()]).toEqual(["Station: Build", ["issue-row-core-t3"]]);
    });

    it("Given a wait station on a floor When the Station menu is opened Then it is not listed", () => {
      // Given
      const floors: IssueFloor[] = [{ key: "core", name: "core", stations: [{ name: "build", title: "Build", agent: true }, { name: "spec_review", title: "Spec review", agent: false }] }];
      showFloors([], floors, "run");

      // When
      openMenu();

      // Then
      expect(screen.queryByTestId("issues-station-spec_review")).toBeNull();
    });
  });

  describe("floor menu", () => {
    const FLOORS: IssueFloor[] = [
      { key: "core", name: "core", stations: [{ name: "triage", title: "Triage", agent: true }, { name: "build", title: "Build", agent: true }] },
      { key: "bugs", name: "bugs", stations: [{ name: "triage", title: "Triage", agent: true }, { name: "fix", title: "Fix", agent: true }] },
    ];
    const on = (factory: string, number: number, status: WorkItemStatus, currentStation: string): FactoryWorkItem => ({
      factory,
      workItem: ticket(number, status, { currentStation, currentTitle: currentStation }),
    });
    const TICKETS = [
      on("bugs", 1, "running", "triage"),
      on("bugs", 2, "running", "fix"),
      on("bugs", 3, "failed", "triage"),
      on("bugs", 4, "needs-input", "triage"),
      on("core", 5, "running", "triage"),
      on("core", 6, "running", "build"),
      on("core", 7, "failed", "build"),
      on("core", 8, "done", "triage"),
      on("core", 9, "running", "triage"),
      on("core", 10, "needs-input", "triage"),
    ];
    const text = (id: string) => screen.getByTestId(id).textContent;
    const countsOf = (picker: string, keys: string[]) => keys.map((k) => text(`${picker}-count-${k}`));
    const choose = (picker: string, key: string) => {
      fireEvent.click(screen.getByTestId(picker));
      fireEvent.click(screen.getByTestId(`${picker}-${key}`));
    };

    it("Given two floors When the Floor menu is opened Then it lists All floors, then core and bugs in floor order", () => {
      // Given
      showRoute(TICKETS, FLOORS, { pill: "run" });

      // When
      fireEvent.click(screen.getByTestId("issues-floor"));

      // Then
      const labels = Array.from(document.querySelectorAll('[data-testid^="issues-floor-label-"]')).map((el) => el.textContent);
      expect(labels).toEqual(["All floors", "core", "bugs"]);
    });

    it("Given floors with colours When the Floor menu is opened Then each floor's option carries a dot in its colour and All floors none", () => {
      // Given
      const coloured = FLOORS.map((f, i) => ({ ...f, color: ["rgb(1, 2, 3)", "rgb(4, 5, 6)"][i]! }));
      showRoute(TICKETS, coloured, { pill: "run" });

      // When
      fireEvent.click(screen.getByTestId("issues-floor"));

      // Then
      const dots = ["all", "core", "bugs"].map((k) => (screen.getByTestId(`issues-floor-${k}`).querySelector(".fr-dot") as HTMLElement | null)?.style.backgroundColor ?? null);
      expect(dots).toEqual([null, "rgb(1, 2, 3)", "rgb(4, 5, 6)"]);
    });

    it("Given a chosen floor When rendered Then the Floor button shows no count", () => {
      // When
      showRoute(TICKETS, FLOORS, { pill: "run", floor: "bugs" });

      // Then
      expect(screen.getByTestId("issues-floor").querySelector(".fr-vn")).toBeNull();
    });

    it("Given running tickets on two floors When bugs is chosen Then only bugs' running tickets are listed and the hash holds floor=bugs", () => {
      // Given
      const hashes: string[] = [];
      showRoute(TICKETS, FLOORS, { pill: "run" }, (hash) => hashes.push(hash));

      // When
      choose("issues-floor", "bugs");

      // Then
      expect([rowIds(), buttonName("issues-floor"), hashes.at(-1)]).toEqual([
        ["issue-row-bugs-t1", "issue-row-bugs-t2"],
        "Floor: bugs",
        "#issues/state=run/floor=bugs",
      ]);
    });

    it("Given the bugs floor chosen When All is chosen Then both floors' running tickets are listed and the hash has no floor segment", () => {
      // Given
      const hashes: string[] = [];
      showRoute(TICKETS, FLOORS, { pill: "run", floor: "bugs" }, (hash) => hashes.push(hash));

      // When
      choose("issues-floor", "all");

      // Then
      expect([rowIds().length, hashes.at(-1)]).toEqual([5, "#issues/state=run"]);
    });

    it("Given core and triage chosen When Running is listed Then every row is a core ticket at triage", () => {
      // When
      showRoute(TICKETS, FLOORS, { pill: "run", floor: "core", station: "triage" });

      // Then
      expect(rowIds()).toEqual(["issue-row-core-t5", "issue-row-core-t9"]);
    });

    it("Given triage chosen and every floor When Running is listed Then the triage tickets of both floors are listed", () => {
      // When
      showRoute(TICKETS, FLOORS, { pill: "run", station: "triage" });

      // Then
      expect(rowIds()).toEqual(["issue-row-bugs-t1", "issue-row-core-t5", "issue-row-core-t9"]);
    });

    it.each([
      ["issues-status", ["need", "fail", "run", "done"]],
      ["issues-floor", ["all", "core", "bugs"]],
      ["issues-station", ["all", "triage", "build", "fix"]],
    ] as [string, string[]][])("Given Running on core at triage and an empty search When each option of %s is chosen in turn Then each lists as many rows as its count", (picker, keys) => {
      // Given
      showRoute(TICKETS, FLOORS, { pill: "run", floor: "core", station: "triage" });
      fireEvent.click(screen.getByTestId(picker));
      const counts = countsOf(picker, keys);
      fireEvent.click(screen.getByTestId(picker));

      // When
      const listed = keys.map((key) => {
        choose(picker, key);
        return String(rowIds().length);
      });

      // Then
      expect(listed).toEqual(counts);
    });

    it("Given core and triage chosen When the Status menu is opened Then each count includes only core's tickets at triage", () => {
      // Given
      showRoute(TICKETS, FLOORS, { pill: "run", floor: "core", station: "triage" });

      // When
      fireEvent.click(screen.getByTestId("issues-status"));

      // Then
      expect(countsOf("issues-status", ["need", "fail", "run", "done"])).toEqual(["1", "0", "2", "1"]);
    });

    it.each([
      ["issues-floor", ["all", "core", "bugs"]],
      ["issues-station", ["all", "triage", "build", "fix"]],
    ] as [string, string[]][])("Given a search that narrows the Running list When the %s menu is opened Then its counts match an empty search", (picker, keys) => {
      // Given
      showRoute(TICKETS, FLOORS, { pill: "run" });
      fireEvent.click(screen.getByTestId(picker));
      const before = countsOf(picker, keys);
      fireEvent.click(screen.getByTestId(picker));
      type("5");

      // When
      fireEvent.click(screen.getByTestId(picker));

      // Then
      expect([rowIds(), countsOf(picker, keys)]).toEqual([["issue-row-core-t5"], before]);
    });

    it("Given bugs and build chosen with no ticket there When Running is listed Then the empty state names the status, floor and station", () => {
      // When
      showRoute(TICKETS, FLOORS, { pill: "run", floor: "bugs", station: "build" });

      // Then
      expect(text("issues-empty")).toBe("No work items matchin Running on bugs at Build");
    });

    it("Given bugs and fix chosen and a search with no match When Running is listed Then the empty state quotes the search and names the status, floor and station", () => {
      // When
      showRoute(TICKETS, FLOORS, { pill: "run", floor: "bugs", station: "fix", q: "zzz" });

      // Then
      expect(text("issues-empty")).toBe("No work items match “zzz”in Running on bugs at Fix");
    });

    it("Given the floor key from #issues/floor=unknown When Running is listed Then the button reads Floor: All and both floors' running tickets are listed", () => {
      // When
      showRoute(TICKETS, FLOORS, { pill: "run", floor: floorFromHash("#issues/floor=unknown") });

      // Then
      expect([buttonName("issues-floor"), rowIds().length]).toEqual(["Floor: All", 5]);
    });

    it("Given the route's Floor menu open When the page loads Then the Floor menu is open", () => {
      // When
      showRoute(TICKETS, FLOORS, { floorMenu: true });

      // Then
      expect(screen.queryByTestId("issues-floor-menu")).not.toBeNull();
    });

    it.each([
      ["issues-floor", "issues-status"],
      ["issues-floor", "issues-station"],
      ["issues-floor", "issues-sort"],
      ["issues-status", "issues-floor"],
      ["issues-station", "issues-floor"],
      ["issues-sort", "issues-floor"],
    ])("Given the %s menu open When the %s button is clicked Then only that second menu is open", (first, second) => {
      // Given
      showRoute(TICKETS, FLOORS, { pill: "run" });
      fireEvent.click(screen.getByTestId(first));

      // When
      fireEvent.click(screen.getByTestId(second));

      // Then
      const open = ["issues-status", "issues-floor", "issues-station", "issues-sort"].filter((id) => screen.queryByTestId(`${id}-menu`) !== null);
      expect(open).toEqual([second]);
    });
  });
});
