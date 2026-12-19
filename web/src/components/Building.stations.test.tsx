import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import type { ReactElement } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Snapshot } from "../issueTypes";
import { Building } from "./Building";
import { FLOORS, hitOf, isHighlighted, isOutlined, mount, snapshot, stationOf, STATIONS, ticket } from "./Building.testkit";

afterEach(cleanup);

describe("Building", () => {
  describe("the running glow", () => {
    const glowOf = (key: string, station: string) => screen.queryByTestId(`bld-glow-${key}-${station}`);
    const dotEl = (key: string, station: string) => screen.getByTestId(`bld-dot-${key}-${station}`);
    const shapes = (key: string) => [...screen.getByTestId(`floor-${key}`).querySelectorAll(".bld-g > *")].map((el) => el.getAttribute("class"));
    const rerenderWith = (rerender: (ui: ReactElement) => void, snapshots: Record<string, Snapshot>) =>
      rerender(<Building floors={FLOORS} snapshots={snapshots} onOpen={vi.fn()} onWorkItem={vi.fn()} />);

    it("Given a running ticket at core's build When the building is drawn Then a 30 by 17 glow centred on build's dot sits right before the dot inside core's drawing group", () => {
      // Given
      const snapshots = { core: snapshot(STATIONS, [ticket(1, "running", "build")]) };

      // When
      mount(snapshots);

      // Then
      const glow = glowOf("core", "build")!;
      const dot = dotEl("core", "build");
      expect(glow.tagName.toLowerCase()).toBe("ellipse");
      expect(glow.getAttribute("class")).toBe("bld-glow");
      expect([glow.getAttribute("rx"), glow.getAttribute("ry")]).toEqual(["30", "17"]);
      expect([glow.getAttribute("cx"), glow.getAttribute("cy")]).toEqual([dot.getAttribute("cx"), dot.getAttribute("cy")]);
      expect(dot.previousElementSibling).toBe(glow);
      expect(glow.closest(".bld-g")).toBe(screen.getByTestId("floor-core").querySelector(".bld-g"));
    });

    it("Given only a needs-input ticket at core's triage When the building is drawn Then no glow is drawn anywhere", () => {
      // Given
      const snapshots = { core: snapshot(STATIONS, [ticket(1, "needs-input", "triage")]) };

      // When
      mount(snapshots);

      // Then
      expect(document.querySelectorAll(".bld-glow")).toHaveLength(0);
    });

    it("Given only idle tickets at core's triage and only held ones at core's build When the building is drawn Then no glow is drawn anywhere", () => {
      // Given
      const snapshots = { core: snapshot(STATIONS, [ticket(1, "idle", "triage"), ticket(2, "held", "build"), ticket(3, "idle", "build")]) };

      // When
      mount(snapshots);

      // Then
      expect(document.querySelectorAll('[data-testid^="bld-glow-"]')).toHaveLength(0);
    });

    it("Given a held and a running ticket at core's build When the building is drawn Then build glows", () => {
      // Given
      const snapshots = { core: snapshot(STATIONS, [ticket(1, "held", "build"), ticket(2, "running", "build")]) };

      // When
      mount(snapshots);

      // Then
      expect(glowOf("core", "build")).not.toBeNull();
    });

    it("Given a needs-input and a running ticket at core's build When it is redrawn with the running one done Then the glow is gone and the rest is unchanged", () => {
      // Given
      const { rerender } = render(
        <Building floors={FLOORS} snapshots={{ core: snapshot(STATIONS, [ticket(1, "needs-input", "build"), ticket(2, "running", "build")]) }} onOpen={vi.fn()} onWorkItem={vi.fn()} />,
      );
      expect(glowOf("core", "build")).not.toBeNull();
      const before = shapes("core").filter((c) => c !== "bld-glow");

      // When
      rerenderWith(rerender, { core: snapshot(STATIONS, [ticket(1, "needs-input", "build"), ticket(2, "done", "build")]) });

      // Then
      expect(glowOf("core", "build")).toBeNull();
      expect(shapes("core")).toEqual(before);
    });

    it("Given a needs-input ticket at core's build When it is redrawn with a second ticket there running Then a glow appears before build's dot and the rest is unchanged", () => {
      // Given
      const { rerender } = render(
        <Building floors={FLOORS} snapshots={{ core: snapshot(STATIONS, [ticket(1, "needs-input", "build")]) }} onOpen={vi.fn()} onWorkItem={vi.fn()} />,
      );
      const before = shapes("core");

      // When
      rerenderWith(rerender, { core: snapshot(STATIONS, [ticket(1, "needs-input", "build"), ticket(2, "running", "build")]) });

      // Then
      expect(dotEl("core", "build").previousElementSibling).toBe(glowOf("core", "build"));
      expect(shapes("core").filter((c) => c !== "bld-glow")).toEqual(before);
    });

    it("Given running triage and review on floor 1 with a needs-input build between them and a running build on floor 2 When the building is drawn Then the glows start 0s, -0.5s and -1s into the pulse in drawing order", () => {
      // Given
      const snapshots = {
        bugs: snapshot(STATIONS, [ticket(1, "running", "triage"), ticket(2, "needs-input", "build"), ticket(3, "running", "review")]),
        core: snapshot(STATIONS, [ticket(4, "running", "build")]),
      };

      // When
      mount(snapshots);

      // Then
      const delays = [glowOf("bugs", "triage"), glowOf("bugs", "review"), glowOf("core", "build")].map((glow) => glow?.style.animationDelay);
      expect(delays).toEqual(["0s", "-0.5s", "-1s"]);
      expect(glowOf("bugs", "build")).toBeNull();
    });
  });

  describe("the station card", () => {
    const cardOf = (key: string, station: string) => screen.queryByTestId(`station-card-${key}-${station}`);
    const anyCard = () => document.querySelector('[data-testid^="station-card-"]');
    const rowsOf = (card: Element) =>
      [...card.querySelectorAll('[data-testid^="station-row-"]')].map((row) => ({
        id: row.getAttribute("data-testid"),
        dot: [...(row.querySelector(".br-dot")?.classList ?? [])].filter((c) => c !== "br-dot"),
        state: row.querySelector(".br-state")?.textContent ?? "",
      }));
    const BUILD_THREE = [ticket(1, "running", "build"), ticket(2, "failed", "build"), ticket(3, "needs-input", "build")];

    it("Given running #1, failed #2 and needs-input #3 at core's build When the pointer enters build's target Then its card names build, counts 3 and lists #3 waiting, #2 failed, #1 with nothing after", () => {
      // Given
      mount({ core: snapshot(STATIONS, BUILD_THREE) });

      // When
      fireEvent.mouseEnter(stationOf("core", "build"));

      // Then
      const card = cardOf("core", "build")!;
      expect(card.querySelector(".bc-name")?.textContent).toBe("build");
      expect(card.querySelector(".bc-count")?.textContent).toBe("3");
      expect(rowsOf(card)).toEqual([
        { id: "station-row-C-3", dot: ["need"], state: "waiting" },
        { id: "station-row-C-2", dot: ["fail"], state: "failed" },
        { id: "station-row-C-1", dot: ["run"], state: "" },
      ]);
    });

    it("Given a running work item C-5 without an issue at core's build When the pointer enters build's target Then its row, keyed by its ref, reads its ref and title", () => {
      // Given
      mount({ core: snapshot(STATIONS, [{ ...ticket(0, "running", "build"), id: "w1", number: undefined, ref: "C-5", title: "Tidy the copy" }]) });

      // When
      fireEvent.mouseEnter(stationOf("core", "build"));

      // Then
      expect(screen.getByTestId("station-row-C-5").textContent).toBe("C-5 Tidy the copy");
    });

    it("Given a running work item of issue #12 numbered F-37 on its floor at core's build When the pointer enters build's target Then its row shows F-37 and not #12", () => {
      // Given
      mount({ core: snapshot(STATIONS, [{ ...ticket(12, "running", "build"), ref: "F-37" }]) });

      // When
      fireEvent.mouseEnter(stationOf("core", "build"));

      // Then
      expect(screen.getByTestId("station-row-F-37").querySelector(".br-id")?.textContent).toBe("F-37");
    });

    it("Given a work item F-37 from issue o/r#937 at core's build When the pointer enters build's target Then its card shows #937 with the GitHub mark linking to the issue", () => {
      // Given
      const url = "https://github.com/o/r/issues/937";
      mount({ core: snapshot(STATIONS, [{ ...ticket(937, "running", "build"), ref: "F-37", links: [{ tracker: "github", key: "o/r#937", url }] }]) });

      // When
      fireEvent.mouseEnter(stationOf("core", "build"));

      // Then
      const link = screen.getByTestId("station-row-F-37").parentElement!.querySelector<HTMLAnchorElement>("a.tracker-link")!;
      expect(link.textContent).toBe("#937");
      expect(link.getAttribute("href")).toBe(url);
      expect(link.querySelector('[data-testid="github-mark"]')).not.toBeNull();
    });

    it("Given a work item started without an issue at core's build When the pointer enters build's target Then its card shows no issue link", () => {
      // Given
      mount({ core: snapshot(STATIONS, [{ ...ticket(0, "running", "build"), id: "w1", number: undefined, ref: "C-5", links: [], title: "Tidy the copy" }]) });

      // When
      fireEvent.mouseEnter(stationOf("core", "build"));

      // Then
      expect(screen.getByTestId("station-card-core-build").querySelector(".tracker-link")).toBeNull();
    });

    it("Given held #1, idle #2 and running #3 at core's build When the pointer enters build's target Then its card lists #3 blue, #1 held grey and #2 idle grey with no state word", () => {
      // Given
      mount({ core: snapshot(STATIONS, [ticket(1, "held", "build"), ticket(2, "idle", "build"), ticket(3, "running", "build")]) });

      // When
      fireEvent.mouseEnter(stationOf("core", "build"));

      // Then
      expect(rowsOf(cardOf("core", "build")!)).toEqual([
        { id: "station-row-C-3", dot: ["run"], state: "" },
        { id: "station-row-C-1", dot: ["held"], state: "" },
        { id: "station-row-C-2", dot: ["idle"], state: "" },
      ]);
    });

    it("Given done #1, closed #2 and running #3 at core's build When the pointer enters build's target Then the card lists only #3", () => {
      // Given
      mount({ core: snapshot(STATIONS, [ticket(1, "done", "build"), ticket(2, "closed", "build"), ticket(3, "running", "build")]) });

      // When
      fireEvent.mouseEnter(stationOf("core", "build"));

      // Then
      expect(rowsOf(cardOf("core", "build")!).map((row) => row.id)).toEqual(["station-row-C-3"]);
    });

    it("Given core's ship holds no open ticket When the pointer enters ship's target Then ship is outlined and no station card shows", () => {
      // Given
      mount({ core: snapshot(STATIONS, [ticket(1, "done", "ship"), ticket(2, "running", "build")]) });

      // When
      fireEvent.mouseEnter(stationOf("core", "ship"));

      // Then
      expect(isOutlined(stationOf("core", "ship"))).toBe(true);
      expect(anyCard()).toBeNull();
    });

    it("Given open tickets at build on bugs, the bottom floor, and on core When the pointer enters each build target in turn Then bugs' card opens upward and core's does not", () => {
      // Given
      mount({ bugs: snapshot(STATIONS, [ticket(4, "running", "build")]), core: snapshot(STATIONS, [ticket(5, "running", "build")]) });
      const opensUp = (key: string) => {
        fireEvent.mouseEnter(stationOf(key, "build"));
        const up = cardOf(key, "build")!.classList.contains("up");
        fireEvent.mouseLeave(stationOf(key, "build"));
        return up;
      };

      // When
      const marks = [opensUp("bugs"), opensUp("core")];

      // Then
      expect(marks).toEqual([true, false]);
    });

    it("Given the pointer on core's build target with its card open When it moves onto the card Then the card stays, core stays highlighted and build stays outlined", () => {
      // Given
      mount({ core: snapshot(STATIONS, BUILD_THREE) });
      fireEvent.mouseEnter(stationOf("core", "build"));
      const card = cardOf("core", "build")!;

      // When
      fireEvent.mouseLeave(stationOf("core", "build"), { relatedTarget: card });
      fireEvent.mouseEnter(card);

      // Then
      expect(cardOf("core", "build")).not.toBeNull();
      expect(FLOORS.map((f) => isHighlighted(f.key))).toEqual([false, true, false]);
      expect(isOutlined(stationOf("core", "build"))).toBe(true);
    });

    it("Given the pointer moved from core's build target onto its card When it leaves the card for empty space Then the card is gone and core is no longer highlighted", () => {
      // Given
      mount({ core: snapshot(STATIONS, BUILD_THREE) });
      fireEvent.mouseEnter(stationOf("core", "build"));
      const card = cardOf("core", "build")!;
      fireEvent.mouseLeave(stationOf("core", "build"), { relatedTarget: card });
      fireEvent.mouseEnter(card);

      // When
      fireEvent.mouseLeave(card);

      // Then
      expect(anyCard()).toBeNull();
      expect(isHighlighted("core")).toBe(false);
    });

    it("Given the pointer moved from core's build target onto review's, with review's card shown When a late leave from build arrives Then review's card is still shown", () => {
      // Given
      mount({ core: snapshot(STATIONS, [ticket(1, "running", "build"), ticket(2, "running", "review")]) });
      fireEvent.mouseEnter(stationOf("core", "build"));
      fireEvent.mouseEnter(stationOf("core", "review"));

      // When
      fireEvent.mouseLeave(stationOf("core", "build"));

      // Then
      expect(cardOf("core", "review")).not.toBeNull();
    });

    it("Given core's review card shown When the pointer leaves review's target for somewhere outside the card Then no card is shown", () => {
      // Given
      mount({ core: snapshot(STATIONS, [ticket(1, "running", "build"), ticket(2, "running", "review")]) });
      fireEvent.mouseEnter(stationOf("core", "build"));
      fireEvent.mouseEnter(stationOf("core", "review"));

      // When
      fireEvent.mouseLeave(stationOf("core", "review"), { relatedTarget: hitOf("core") });

      // Then
      expect(anyCard()).toBeNull();
    });

    it("Given core's build card open When the row of #2 is clicked Then ticket t2 on core opens once and no floor opens", () => {
      // Given
      const { onOpen, onWorkItem } = mount({ core: snapshot(STATIONS, BUILD_THREE) });
      fireEvent.mouseEnter(stationOf("core", "build"));

      // When
      fireEvent.click(screen.getByTestId("station-row-C-2"));

      // Then
      expect(onWorkItem).toHaveBeenCalledExactlyOnceWith("core", "t2");
      expect(onOpen).not.toHaveBeenCalled();
    });
  });
});
