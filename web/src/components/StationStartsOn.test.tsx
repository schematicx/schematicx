import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StationStartsOn } from "./StationStartsOn";

afterEach(cleanup);

const mount = (startsOn: unknown) => {
  const onChange = vi.fn();
  render(<StationStartsOn startsOn={startsOn} problems={[]} onChange={onChange} />);
  return onChange;
};

// The panel with its starts_on kept, as the page keeps it in the draft; `seen` gets each written value.
function Kept({ start, seen }: { start: unknown; seen: (value: unknown) => void }) {
  const [startsOn, setStartsOn] = useState(start);
  return (
    <StationStartsOn
      startsOn={startsOn}
      problems={[]}
      onChange={(patch) => {
        seen(patch['starts_on']);
        setStartsOn(patch['starts_on']);
      }}
    />
  );
}

describe("starts_on rows", () => {
  it("Given a label, a schedule and manual When the panel renders Then each has its row in that order", () => {
    // Given
    const startsOn = { manual: true, schedule: "@daily", label: "factory:ready" };

    // When
    mount(startsOn);

    // Then
    expect(within(screen.getByTestId("fe-trigger-0")).getByText("issue")).toBeTruthy();
    expect(screen.getByTestId("fe-label-0-factory:ready")).toBeTruthy();
    expect((screen.getByTestId("fe-cron-1") as HTMLInputElement).value).toBe("@daily");
    expect(within(screen.getByTestId("fe-trigger-2")).getByText("manual")).toBeTruthy();
  });

  it("Given the old list form When the panel renders Then nothing starts work here", () => {
    // Given
    const startsOn = [{ issue: { labels: ["factory:triage"] } }, "manual"];

    // When
    mount(startsOn);

    // Then
    expect(screen.queryByTestId("fe-trigger-0")).toBeNull();
    expect(screen.getByText("Nothing starts work here; work comes from other stations.")).toBeTruthy();
  });
});

describe("label", () => {
  it("Given a label When its chip is removed Then starts_on keeps only manual", () => {
    // Given
    const onChange = mount({ label: "factory:ready", manual: true });

    // When
    fireEvent.click(screen.getByTestId("fe-label-remove-0-factory:ready"));

    // Then
    expect(onChange).toHaveBeenCalledWith({ starts_on: { manual: true } });
  });

  it("Given only a label When its row is removed Then starts_on is removed", () => {
    // Given
    const onChange = mount({ label: "factory:ready" });

    // When
    fireEvent.click(screen.getByTestId("fe-trigger-remove-0"));

    // Then
    expect(onChange).toHaveBeenCalledWith({ starts_on: undefined });
  });

  it("Given no label When an issue label is added and typed with spaces around it Then starts_on has the trimmed label", () => {
    // Given
    const seen = vi.fn();
    render(<Kept start={{ manual: true }} seen={seen} />);
    fireEvent.click(screen.getByTestId("fe-add-issue"));

    // When
    const field = screen.getByTestId("fe-label-add-0");
    fireEvent.change(field, { target: { value: "  intake " } });
    fireEvent.blur(field);

    // Then
    expect(seen).toHaveBeenLastCalledWith({ label: "intake", manual: true });
  });

  it("Given an added issue row When an empty label is entered Then nothing is written", () => {
    // Given
    const onChange = mount({ manual: true });
    fireEvent.click(screen.getByTestId("fe-add-issue"));

    // When
    fireEvent.keyDown(screen.getByTestId("fe-label-add-0"), { key: "Enter" });

    // Then
    expect(onChange).not.toHaveBeenCalled();
  });

  it("Given a label When the panel renders Then no second label can be added", () => {
    // Given
    const startsOn = { label: "factory:ready" };

    // When
    mount(startsOn);

    // Then
    expect(screen.queryByTestId("fe-label-add-0")).toBeNull();
    expect(screen.queryByTestId("fe-add-issue")).toBeNull();
  });
});

describe("schedule and manual", () => {
  it("Given a schedule with repos When the schedule is removed Then its repos go with it", () => {
    // Given
    const onChange = mount({ schedule: "@daily", repos: ["acme/web"], manual: true });

    // When
    fireEvent.click(screen.getByTestId("fe-trigger-remove-0"));

    // Then
    expect(onChange).toHaveBeenCalledWith({ starts_on: { manual: true } });
  });

  it("Given a label When a schedule is added Then starts_on has the label and the default schedule", () => {
    // Given
    const onChange = mount({ label: "factory:ready" });

    // When
    fireEvent.click(screen.getByTestId("fe-add-schedule"));

    // Then
    expect(onChange).toHaveBeenCalledWith({ starts_on: { label: "factory:ready", schedule: "0 6 * * 1" } });
  });

  it("Given nothing When manual is added Then starts_on is manual true", () => {
    // Given
    const onChange = mount(undefined);

    // When
    fireEvent.click(screen.getByTestId("fe-add-manual"));

    // Then
    expect(onChange).toHaveBeenCalledWith({ starts_on: { manual: true } });
  });
});
