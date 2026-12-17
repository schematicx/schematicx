import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { FilterRow, type FilterPicker, type FilterSearch } from "./FilterRow";

afterEach(cleanup);

const picker: FilterPicker = { id: "x-status", label: "Status", value: "All", open: false, onOpen: () => {}, options: [] };

const search = (more: Partial<FilterSearch> = {}): FilterSearch => ({ id: "x-search", query: "", onQuery: () => {}, placeholder: "Search things", ...more });

describe("the search field", () => {
  it("Given no search When the row is drawn Then it has no text field", () => {
    // Given
    const props = { pickers: [picker] };

    // When
    render(<FilterRow {...props} />);

    // Then
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("Given a search with a query When the row is drawn Then the field shows the query and the placeholder", () => {
    // Given
    const props = { pickers: [picker], search: search({ query: "snap" }) };

    // When
    render(<FilterRow {...props} />);

    // Then
    const field = screen.getByTestId<HTMLInputElement>("x-search");
    expect([field.value, field.placeholder]).toEqual(["snap", "Search things"]);
  });

  it("Given a search When text is typed Then the new text is passed on", () => {
    // Given
    const typed: string[] = [];
    render(<FilterRow pickers={[picker]} search={search({ onQuery: (q) => typed.push(q) })} />);

    // When
    fireEvent.change(screen.getByTestId("x-search"), { target: { value: "grid" } });

    // Then
    expect(typed).toEqual(["grid"]);
  });

  it("Given a search and focus on the page When / is pressed Then the field takes the focus", () => {
    // Given
    render(<FilterRow pickers={[picker]} search={search()} />);

    // When
    fireEvent.keyDown(document, { key: "/" });

    // Then
    expect(document.activeElement).toBe(screen.getByTestId("x-search"));
  });
});
