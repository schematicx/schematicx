import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { FilterRow, type FilterPicker, type FilterSort } from "./FilterRow";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const picker: FilterPicker = { id: "x-status", label: "Status", value: "Open", open: false, onOpen: () => {}, options: [] };
const sort: FilterSort = { id: "x-sort", label: "Newest", open: false, onOpen: () => {}, options: [] };

const KINDS = ["fail", "need", "merged"];

function MultiRow() {
  const [open, setOpen] = useState(true);
  const [picked, setPicked] = useState<string[]>([]);
  const multi: FilterPicker = {
    id: "x-kind",
    label: "Kind",
    value: picked.length === 0 ? "All" : picked.join(","),
    open,
    onOpen: setOpen,
    multi: true,
    options: KINDS.map((key) => ({
      key,
      label: key,
      checked: picked.includes(key),
      count: 1,
      onChoose: () => setPicked((now) => (now.includes(key) ? now.filter((k) => k !== key) : [...now, key])),
    })),
  };
  return (
    <>
      <FilterRow searchId="x-search" query="" onQuery={() => {}} placeholder="Search" pickers={[multi]} />
      <p data-testid="outside">outside</p>
    </>
  );
}

const choose = (testId: string) => {
  const item = screen.getByTestId(testId);
  fireEvent.mouseDown(item);
  fireEvent.click(item);
};
const checkedOf = (testId: string) => screen.getByTestId(testId).getAttribute("aria-checked");

describe("FilterRow", () => {
  it("Given no sort When rendered Then the row has the search and the picker but no sort button", () => {
    // Given / When
    render(<FilterRow searchId="x-search" query="" onQuery={() => {}} placeholder="Search" pickers={[picker]} />);

    // Then
    expect(screen.getByTestId("x-search")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Status Open" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /^Sort:/ })).toBeNull();
  });

  it("Given a sort When rendered Then the row ends with the sort button named by the current sort", () => {
    // Given / When
    render(<FilterRow searchId="x-search" query="" onQuery={() => {}} placeholder="Search" pickers={[picker]} sort={sort} />);

    // Then
    expect(screen.getByTestId("x-sort").getAttribute("aria-label")).toBe("Sort: Newest");
  });

  it("Given a sort without text When rendered Then its button shows only the sort icon", () => {
    // Given / When
    render(<FilterRow searchId="x-search" query="" onQuery={() => {}} placeholder="Search" pickers={[picker]} sort={sort} />);

    // Then
    expect(screen.getByTestId("x-sort").textContent).toBe("⇅");
  });

  it("Given a sort with the text 14d labelled Period When rendered Then its button shows 14d with a caret and is named Period: 14d", () => {
    // Given
    const period: FilterSort = { id: "x-period", label: "Period", text: "14d", open: false, onOpen: () => {}, options: [] };

    // When
    render(<FilterRow searchId="x-search" query="" onQuery={() => {}} placeholder="Search" pickers={[picker]} sort={period} />);

    // Then
    const button = screen.getByTestId("x-period");
    expect([button.textContent, button.getAttribute("aria-label")]).toEqual(["14d▾", "Period: 14d"]);
  });

  it("Given an open single-choice picker When rendered Then its items are menu radio items", () => {
    // Given
    const single: FilterPicker = { ...picker, open: true, options: [{ key: "open", label: "Open", checked: true, onChoose: () => {} }] };

    // When
    render(<FilterRow searchId="x-search" query="" onQuery={() => {}} placeholder="Search" pickers={[single]} />);

    // Then
    expect(screen.getByTestId("x-status-open").getAttribute("role")).toBe("menuitemradio");
  });

  it("Given an open multi picker When rendered Then every item is a menu checkbox item with its count", () => {
    // Given / When
    render(<MultiRow />);

    // Then
    expect(KINDS.map((k) => screen.getByTestId(`x-kind-${k}`).getAttribute("role"))).toEqual(["menuitemcheckbox", "menuitemcheckbox", "menuitemcheckbox"]);
    expect(screen.getByTestId("x-kind-count-need").textContent).toBe("1");
  });

  it("Given an open multi picker When two items are chosen Then the menu stays open with both checked", () => {
    // Given
    render(<MultiRow />);

    // When
    choose("x-kind-fail");
    choose("x-kind-need");

    // Then
    expect(screen.getByTestId("x-kind-menu")).toBeTruthy();
    expect(KINDS.map((k) => checkedOf(`x-kind-${k}`))).toEqual(["true", "true", "false"]);
    expect(screen.getByTestId("x-kind").getAttribute("aria-label")).toBe("Kind fail,need");
  });

  it("Given a multi picker with one item checked When that item is chosen again Then it is unchecked and the menu stays open", () => {
    // Given
    render(<MultiRow />);
    choose("x-kind-fail");

    // When
    choose("x-kind-fail");

    // Then
    expect(screen.getByTestId("x-kind-menu")).toBeTruthy();
    expect(checkedOf("x-kind-fail")).toBe("false");
  });

  it("Given an open multi picker When Escape is pressed Then the menu closes", () => {
    // Given
    render(<MultiRow />);

    // When
    fireEvent.keyDown(document, { key: "Escape" });

    // Then
    expect(screen.queryByTestId("x-kind-menu")).toBeNull();
  });

  it("Given an open multi picker When the pointer goes down outside the row Then the menu closes", () => {
    // Given
    render(<MultiRow />);

    // When
    fireEvent.mouseDown(screen.getByTestId("outside"));

    // Then
    expect(screen.queryByTestId("x-kind-menu")).toBeNull();
  });

  it("Given a browser without ResizeObserver When a picker is open Then its menu is shown", () => {
    // Given
    vi.stubGlobal("ResizeObserver", undefined);
    const single: FilterPicker = { ...picker, open: true, options: [{ key: "open", label: "Open", checked: true, onChoose: () => {} }] };

    // When
    render(<FilterRow searchId="x-search" query="" onQuery={() => {}} placeholder="Search" pickers={[single]} />);

    // Then
    expect(screen.getByTestId("x-status-open")).toBeTruthy();
  });
});
