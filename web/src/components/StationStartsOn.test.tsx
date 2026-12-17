import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StationStartsOn } from "./StationStartsOn";

afterEach(cleanup);

const mount = (startsOn: unknown) => {
  const onChange = vi.fn();
  render(<StationStartsOn startsOn={startsOn} problems={[]} onChange={onChange} />);
  return onChange;
};
const repoField = () => screen.getByTestId("fe-starts-repos-add") as HTMLInputElement;

describe("starts_on repos", () => {
  it("Given a schedule on acme/billing When acme/billing is entered again Then nothing is added and the field is cleared", () => {
    // Given
    const onChange = mount({ schedule: "@daily", repos: ["acme/billing"] });
    fireEvent.change(repoField(), { target: { value: " acme/billing " } });

    // When
    fireEvent.keyDown(repoField(), { key: "Enter" });

    // Then
    expect([onChange.mock.calls, repoField().value]).toEqual([[], ""]);
  });

  it("Given a schedule on acme/billing When the repo is removed Then starts_on keeps the schedule alone", () => {
    // Given
    const onChange = mount({ schedule: "@daily", repos: ["acme/billing"] });

    // When
    fireEvent.click(screen.getByTestId("fe-starts-repos-remove-acme/billing"));

    // Then
    expect(onChange).toHaveBeenCalledWith({ starts_on: { schedule: "@daily" } });
  });

  it("Given no repos When the panel shows Then it says a schedule runs in every repo", () => {
    // Given
    mount({ schedule: "@daily" });

    // When reading the note
    // Then
    expect(screen.getByText("Every repo, when there is a schedule.")).toBeTruthy();
  });
});

describe("starts_on manual", () => {
  it("Given only manual on When it is switched off Then starts_on is removed", () => {
    // Given
    const onChange = mount({ manual: true });

    // When
    fireEvent.click(screen.getByTestId("fe-starts-manual"));

    // Then
    expect(onChange).toHaveBeenCalledWith({ starts_on: undefined });
  });
});
