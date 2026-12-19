import { cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { Point } from "../lib/building";
import { agent, dotOf, FLOORS, hitOf, inside, isHighlighted, isOutlined, labelTop, mount, outlineOf, snapshot, stationOf, STATIONS, ticket } from "./Building.testkit";

afterEach(cleanup);

describe("Building", () => {
  it("Given three floors When the building is drawn Then bugs is lowest, minimal highest and the labels number them 1, 2, 3", () => {
    // Given
    const snapshots = {};

    // When
    mount(snapshots);

    // Then
    expect(labelTop("bugs")).toBeGreaterThan(labelTop("core"));
    expect(labelTop("core")).toBeGreaterThan(labelTop("minimal"));
    const numbers = FLOORS.map((f) => screen.getByTestId(`floor-label-${f.key}`).querySelector(".bld-num")?.textContent);
    expect(numbers).toEqual(["1", "2", "3"]);
  });

  it("Given stations with a needs-you, a failed, a running and no ticket When the building is drawn Then their blocks get lime, red, blue and no dot", () => {
    // Given
    const snapshots = { core: snapshot(STATIONS, [ticket(1, "needs-input", "triage"), ticket(2, "failed", "build"), ticket(3, "running", "review")]) };

    // When
    mount(snapshots);

    // Then
    expect(screen.getByTestId("floor-core").querySelectorAll(".bld-block")).toHaveLength(4);
    expect(dotOf("core", "triage")).toBe("bld-dot need");
    expect(dotOf("core", "build")).toBe("bld-dot fail");
    expect(dotOf("core", "review")).toBe("bld-dot run");
    expect(dotOf("core", "ship")).toBeNull();
  });

  it("Given a station with only idle tickets, one with only a held ticket and one with a held and a running ticket When the building is drawn Then their blocks get idle grey, held grey and blue", () => {
    // Given
    const snapshots = {
      core: snapshot(STATIONS, [ticket(1, "idle", "triage"), ticket(2, "idle", "triage"), ticket(3, "held", "build"), ticket(4, "held", "review"), ticket(5, "running", "review")]),
    };

    // When
    mount(snapshots);

    // Then
    expect(dotOf("core", "triage")).toBe("bld-dot idle");
    expect(dotOf("core", "build")).toBe("bld-dot held");
    expect(dotOf("core", "review")).toBe("bld-dot run");
  });

  it("Given a floor with two tickets needing you and a failed one, and a floor with only a running one When drawn Then only the first label has a 2 pill and a red dot", () => {
    // Given
    const snapshots = {
      core: snapshot(STATIONS, [ticket(1, "needs-input", "triage"), ticket(2, "needs-input", "review"), ticket(3, "failed", "build")]),
      bugs: snapshot(STATIONS, [ticket(4, "running", "build")]),
    };

    // When
    mount(snapshots);

    // Then
    expect(screen.getByTestId("bld-need-core").textContent).toBe("2");
    expect(screen.getByTestId("bld-fail-core")).toBeTruthy();
    expect(screen.queryByTestId("bld-need-bugs")).toBeNull();
    expect(screen.queryByTestId("bld-fail-bugs")).toBeNull();
  });

  it("Given the building When the pointer enters floor-core Then core is highlighted and the other floors are not", () => {
    // Given
    mount();

    // When
    fireEvent.mouseEnter(screen.getByTestId("floor-core"));

    // Then
    expect(FLOORS.map((f) => isHighlighted(f.key))).toEqual([false, true, false]);
  });

  it("Given the building When the pointer enters core's hit outline Then only core is highlighted and its drawing stays in place without a transform", () => {
    // Given
    mount();
    const group = screen.getByTestId("floor-core").querySelector(".bld-g")!;
    const resting = screen.getByTestId("floor-core").querySelector(".bld-top")!.getAttribute("points");

    // When
    fireEvent.mouseEnter(hitOf("core"));

    // Then
    // jsdom does not load styles.css; styles.test.ts checks that no rule moves .bld-g of a highlighted floor.
    expect(FLOORS.map((f) => isHighlighted(f.key))).toEqual([false, true, false]);
    expect(group.getAttribute("transform")).toBeNull();
    expect(group.getAttribute("style")).toBeNull();
    expect(screen.getByTestId("floor-core").querySelector(".bld-top")!.getAttribute("points")).toBe(resting);
  });

  it("Given the pointer over core's label When it leaves Then no floor is highlighted", () => {
    // Given
    mount();
    fireEvent.mouseEnter(screen.getByTestId("floor-label-core"));
    expect(isHighlighted("core")).toBe(true);

    // When
    fireEvent.mouseLeave(screen.getByTestId("floor-label-core"));

    // Then
    expect(FLOORS.map((f) => isHighlighted(f.key))).toEqual([false, false, false]);
  });

  it("Given the building When the bugs hit outline is clicked Then the bugs floor opens", () => {
    // Given
    const { onOpen } = mount();

    // When
    fireEvent.click(hitOf("bugs"));

    // Then
    expect(onOpen).toHaveBeenCalledWith("bugs");
  });

  it("Given running ticket 3 at core's review When core's hit outline is clicked Then core's floor opens and no ticket does", () => {
    // Given
    const { onOpen, onWorkItem } = mount({ core: snapshot(STATIONS, [ticket(3, "running", "review")]) });

    // When
    fireEvent.click(hitOf("core"));

    // Then
    expect(onOpen).toHaveBeenCalledWith("core");
    expect(onWorkItem).not.toHaveBeenCalled();
  });

  it("Given running ticket 3 at core's review When review's station target is clicked Then core's floor opens and no ticket does", () => {
    // Given
    const { onOpen, onWorkItem } = mount({ core: snapshot(STATIONS, [ticket(3, "running", "review")]) });

    // When
    fireEvent.click(stationOf("core", "review"));

    // Then
    expect(onOpen).toHaveBeenCalledExactlyOnceWith("core");
    expect(onWorkItem).not.toHaveBeenCalled();
  });

  it("Given core at rest When the pointer enters its hit outline Then core is highlighted while its single hit outline stays outside the drawing group with unchanged points", () => {
    // Given
    mount();
    const resting = hitOf("core").getAttribute("points");

    // When
    fireEvent.mouseEnter(hitOf("core"));

    // Then
    expect(isHighlighted("core")).toBe(true);
    expect(screen.getByTestId("floor-core").querySelectorAll(".bld-hit")).toHaveLength(1);
    expect(hitOf("core").closest(".bld-g")).toBeNull();
    expect(hitOf("core").getAttribute("points")).toBe(resting);
  });

  it("Given a point inside both core's and bugs' hit outlines When the pointer enters core's hit outline there Then core, drawn above bugs, is highlighted and bugs is not", () => {
    // Given
    mount();
    const pointer: Point = [300, 300];
    expect(inside(outlineOf("core"), pointer)).toBe(true);
    expect(inside(outlineOf("bugs"), pointer)).toBe(true);
    expect(hitOf("bugs").compareDocumentPosition(hitOf("core")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    // When
    fireEvent.mouseEnter(hitOf("core"));

    // Then
    expect(FLOORS.map((f) => isHighlighted(f.key))).toEqual([false, true, false]);
  });

  it("Given core highlighted When the pointer enters bugs' hit outline Then the highlight moves to bugs", () => {
    // Given
    mount();
    fireEvent.mouseEnter(hitOf("core"));

    // When
    fireEvent.mouseEnter(hitOf("bugs"));

    // Then
    expect(FLOORS.map((f) => isHighlighted(f.key))).toEqual([true, false, false]);
  });

  it("Given the building When drawn Then the visible faces are .bld-top and .bld-side polygons inside the drawing group and only the hit outline is .bld-hit", () => {
    // Given
    const snapshots = {};

    // When
    mount(snapshots);

    // Then
    // jsdom does not load styles.css, so this checks the classes; styles.test.ts checks their pointer-events rules.
    const core = screen.getByTestId("floor-core");
    const faces = [...core.querySelectorAll(".bld-top, .bld-side")];
    expect(faces).toHaveLength(3);
    expect(faces.every((face) => face.closest(".bld-g") !== null && !face.classList.contains("bld-hit"))).toBe(true);
    expect([...core.querySelectorAll(".bld-hit")]).toEqual([hitOf("core")]);
  });

  it("Given four agent stations on core and a ticket at only review When the building is drawn Then each of the four stations has its target, the empty ones too", () => {
    // Given
    const snapshots = { core: snapshot(STATIONS, [ticket(3, "running", "review")]) };

    // When
    mount(snapshots);

    // Then
    const targets = [...screen.getByTestId("floor-core").querySelectorAll('[data-testid^="floor-station-core-"]')];
    expect(targets.map((target) => target.getAttribute("data-testid"))).toEqual([
      "floor-station-core-triage",
      "floor-station-core-build",
      "floor-station-core-review",
      "floor-station-core-ship",
    ]);
  });

  it("Given a station named spec_review When the building is drawn Then its target's test id uses the slug spec-review", () => {
    // Given
    const snapshots = { core: snapshot([agent("spec_review")]) };

    // When
    mount(snapshots);

    // Then
    expect(stationOf("core", "spec-review")).toBeTruthy();
  });

  it("Given stations on every floor When the building is drawn Then each station target comes after its floor's hit outline, before the next floor's, outside the drawing group", () => {
    // Given
    const snapshots = { bugs: snapshot(STATIONS), core: snapshot(STATIONS), minimal: snapshot(STATIONS) };

    // When
    mount(snapshots);

    // Then
    const follows = (first: Element, second: Element) => (first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;
    const placed = (key: string, next: string | null) =>
      STATIONS.every((s) => {
        const target = stationOf(key, s.name);
        return follows(hitOf(key), target) && (next === null || follows(target, hitOf(next))) && target.closest(".bld-g") === null;
      });
    expect([placed("bugs", "core"), placed("core", "minimal"), placed("minimal", null)]).toEqual([true, true, true]);
  });

  it("Given core's review target When the pointer enters it Then review is outlined, no other target is, and core alone is highlighted", () => {
    // Given
    mount({ core: snapshot(STATIONS), bugs: snapshot(STATIONS) });

    // When
    fireEvent.mouseEnter(stationOf("core", "review"));

    // Then
    const outlined = [...document.querySelectorAll('[data-testid^="floor-station-"]')].filter(isOutlined);
    expect(outlined).toEqual([stationOf("core", "review")]);
    expect(FLOORS.map((f) => isHighlighted(f.key))).toEqual([false, true, false]);
  });

  it("Given core's review target outlined When the pointer leaves it Then no target is outlined", () => {
    // Given
    mount({ core: snapshot(STATIONS) });
    fireEvent.mouseEnter(stationOf("core", "review"));
    expect(isOutlined(stationOf("core", "review"))).toBe(true);

    // When
    fireEvent.mouseLeave(stationOf("core", "review"));

    // Then
    expect([...document.querySelectorAll('[data-testid^="floor-station-"]')].filter(isOutlined)).toEqual([]);
  });

  it("Given the pointer on core's hit outline When it moves onto core's build target and back onto the outline Then core stays highlighted throughout, the block is outlined only while pointed at", () => {
    // Given
    mount({ core: snapshot(STATIONS) });
    const target = stationOf("core", "build");
    // A browser fires mouseout on the element left and mouseover on the one entered, each naming the other.
    const move = (from: Element, to: Element) => {
      fireEvent.mouseOut(from, { relatedTarget: to });
      fireEvent.mouseOver(to, { relatedTarget: from });
    };
    const state = () => ({ floors: FLOORS.map((f) => isHighlighted(f.key)), outlined: isOutlined(target) });
    fireEvent.mouseEnter(hitOf("core"));
    const seen = [state()];
    move(hitOf("core"), target);
    seen.push(state());

    // When
    move(target, hitOf("core"));

    // Then
    seen.push(state());
    expect(seen).toEqual([
      { floors: [false, true, false], outlined: false },
      { floors: [false, true, false], outlined: true },
      { floors: [false, true, false], outlined: false },
    ]);
  });

  it("Given an empty station on core When its target is clicked Then core's floor opens and no ticket does", () => {
    // Given
    const { onOpen, onWorkItem } = mount({ core: snapshot(STATIONS) });

    // When
    fireEvent.click(stationOf("core", "ship"));

    // Then
    expect(onOpen).toHaveBeenCalledExactlyOnceWith("core");
    expect(onWorkItem).not.toHaveBeenCalled();
  });

  it("Given the building When the minimal label is clicked Then the minimal floor opens", () => {
    // Given
    const { onOpen } = mount();

    // When
    fireEvent.click(screen.getByTestId("floor-label-minimal"));

    // Then
    expect(onOpen).toHaveBeenCalledWith("minimal");
  });
});
