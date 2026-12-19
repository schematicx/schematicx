import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StationStartsOn } from "./StationStartsOn";

afterEach(cleanup);

const mount = (startsOn: unknown) => {
  const onChange = vi.fn();
  render(<StationStartsOn startsOn={startsOn} problems={[]} onChange={onChange} />);
  return onChange;
};
const labelField = () => screen.getByTestId("fe-label-add-0") as HTMLInputElement;
const type = (value: string) => fireEvent.change(labelField(), { target: { value } });

describe("label add field", () => {
  it("Given an issue trigger with label bugs When bugs is entered again Then nothing is added and the field is cleared", () => {
    // Given
    const onChange = mount([{ issue: { labels: ["bugs"] } }]);
    type("bugs");

    // When
    fireEvent.keyDown(labelField(), { key: "Enter" });

    // Then
    expect(onChange).not.toHaveBeenCalled();
    expect(labelField().value).toBe("");
  });

  it("Given an issue trigger with label bugs When bugs with spaces around it is entered Then nothing is added and the field is cleared", () => {
    // Given
    const onChange = mount([{ issue: { labels: ["bugs"] } }]);
    type(" bugs ");

    // When
    fireEvent.keyDown(labelField(), { key: "Enter" });

    // Then
    expect(onChange).not.toHaveBeenCalled();
    expect(labelField().value).toBe("");
  });

  it("Given an issue trigger and an empty label field When Enter is pressed Then nothing is added", () => {
    // Given
    const onChange = mount([{ issue: { labels: [] } }]);

    // When
    fireEvent.keyDown(labelField(), { key: "Enter" });

    // Then
    expect(onChange).not.toHaveBeenCalled();
  });

  it("Given an issue trigger and a label field with only spaces When the field loses focus Then nothing is added", () => {
    // Given
    const onChange = mount([{ issue: { labels: [] } }]);
    type("   ");

    // When
    fireEvent.blur(labelField());

    // Then
    expect(onChange).not.toHaveBeenCalled();
  });

  it("Given text in the label field When a key other than Enter is pressed Then nothing is added and the text stays", () => {
    // Given
    const onChange = mount([{ issue: { labels: [] } }]);
    type("intake");

    // When
    fireEvent.keyDown(labelField(), { key: "a" });

    // Then
    expect(onChange).not.toHaveBeenCalled();
    expect(labelField().value).toBe("intake");
  });

  it("Given untrimmed text in the label field When the field loses focus Then the trimmed label is added once", () => {
    // Given
    const onChange = mount([{ issue: { labels: ["bugs"] } }, "manual"]);
    type("  intake ");

    // When
    fireEvent.blur(labelField());

    // Then
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith({ starts_on: [{ issue: { labels: ["bugs", "intake"] } }, "manual"] });
  });
});

describe("unknown trigger", () => {
  it("Given a starts_on item of no known kind When the panel renders Then its row shows ? as the kind and the item's text", () => {
    // Given
    const startsOn = [{ webhook: "push" }];

    // When
    mount(startsOn);

    // Then
    const row = within(screen.getByTestId("fe-trigger-0"));
    expect(row.getByText("?")).toBeTruthy();
    expect(row.getByText('{"webhook":"push"}')).toBeTruthy();
  });

  it("Given an unknown item between two known triggers When its remove button is clicked Then only that item is removed", () => {
    // Given
    const onChange = mount(["manual", { webhook: "push" }, { schedule: "0 6 * * 1" }]);

    // When
    fireEvent.click(screen.getByTestId("fe-trigger-remove-1"));

    // Then
    expect(onChange).toHaveBeenCalledWith({ starts_on: ["manual", { schedule: "0 6 * * 1" }] });
  });
});
