import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { AllowCard, type AllowAnswer } from "./AllowCard";

afterEach(cleanup);

const NOW = Date.UTC(2026, 10, 2, 12);
const READ = ["factory_status", "list_work_items", "get_work_item", "read_run", "activity"];

function open(onAnswer?: (answer: AllowAnswer) => Promise<boolean>) {
  render(<AllowCard app="Claude Code" redirect="http://localhost:53682/callback" defaultName="Claude Code" now={NOW} onAnswer={onAnswer} />);
}

const chips = () => Array.from(screen.getByTestId("allow-field").querySelectorAll("[data-testid^='allow-chip-']")).map((c) => c.getAttribute("data-testid")!.slice("allow-chip-".length));
const checked = (key: string) => screen.getByTestId(`allow-level-${key}`).getAttribute("aria-checked");
const allow = () => screen.getByTestId<HTMLButtonElement>("allow-allow");
const menuItem = (name: string) => within(screen.getByTestId("allow-add-menu")).getByText(name).closest("button")!;

function openAdvancedAt(level: string) {
  fireEvent.click(screen.getByTestId(`allow-level-${level}`));
  fireEvent.click(screen.getByTestId("allow-advanced"));
}

test("Given Read only picked When one permission is removed Then the level turns custom and Allow counts the rest", () => {
  // Given Read only picked with Advanced open
  open();
  openAdvancedAt("read");

  // When activity is removed
  fireEvent.click(screen.getByLabelText("Remove activity"));

  // Then no level is checked, four chips stay and Allow names the count
  expect(["read", "write", "full"].map(checked)).toEqual(["false", "false", "false"]);
  expect(chips()).toEqual(READ.slice(0, 4));
  expect(screen.getByTestId("allow-advanced").textContent).toContain("4 of 14");
  expect(allow().textContent).toBe("Allow 4 permissions");
});

test("Given Read only with one permission removed When it is added back from the picker Then Read only is checked again", () => {
  // Given Read only picked and get_work_item removed
  open();
  openAdvancedAt("read");
  fireEvent.click(screen.getByLabelText("Remove get_work_item"));

  // When get_work_item is added from the picker
  fireEvent.click(screen.getByTestId("allow-add"));
  fireEvent.click(menuItem("get_work_item"));

  // Then it sits in its own place again and the level is Read only
  expect(chips()).toEqual(READ);
  expect(checked("read")).toBe("true");
  expect(allow().textContent).toBe("Allow read only");
});

test("Given Read only picked When an override and then a write permission are added Then the chips run read, write, override", () => {
  // Given Read only picked with Advanced open
  open();
  openAdvancedAt("read");

  // When end_work_item and then retry are added from the picker
  fireEvent.click(screen.getByTestId("allow-add"));
  fireEvent.click(menuItem("end_work_item"));
  fireEvent.click(menuItem("retry"));

  // Then retry comes before end_work_item and the level is custom
  expect(chips()).toEqual([...READ, "retry", "end_work_item"]);
  expect(checked("read")).toBe("false");
  expect(allow().textContent).toBe("Allow 7 permissions");
});

test("Given Read only picked When the picker opens Then it offers the write and override permissions, each override with its only line", () => {
  // Given Read only picked with Advanced open
  open();
  openAdvancedAt("read");

  // When the picker opens
  fireEvent.click(screen.getByTestId("allow-add"));

  // Then it holds no read permission and shows when each override applies
  const menu = screen.getByTestId("allow-add-menu");
  expect(within(menu).queryByText("activity")).toBeNull();
  expect(within(menu).getByText("Write")).toBeTruthy();
  expect(within(menu).getByText("Overrides")).toBeTruthy();
  expect(within(menu).queryByText("Read")).toBeNull();
  expect(within(menu).getByText("Only when its PR is merged or its issue is closed, and none of its runs is queued, running or waiting.")).toBeTruthy();
  expect(within(menu).getByText("One more review round past the limit.")).toBeTruthy();
  expect(within(menu).getByText("Only when the new commit's tree matches the reviewed one.")).toBeTruthy();
});

test("Given Full access picked When the picker opens Then it says every permission is already in", () => {
  // Given Full access picked with Advanced open
  open();
  openAdvancedAt("full");

  // When the picker opens
  fireEvent.click(screen.getByTestId("allow-add"));

  // Then it has nothing left to offer
  expect(within(screen.getByTestId("allow-add-menu")).getByText("Every permission is already in.")).toBeTruthy();
  expect(screen.queryAllByRole("option")).toHaveLength(0);
});

test("Given the picker open When Escape is pressed Then it closes", () => {
  // Given the picker open
  open();
  openAdvancedAt("read");
  fireEvent.click(screen.getByTestId("allow-add"));

  // When Escape is pressed
  fireEvent.keyDown(document, { key: "Escape" });

  // Then the picker is gone
  expect(screen.queryByTestId("allow-add-menu")).toBeNull();
});

test("Given the picker open When another key is pressed Then it stays open", () => {
  // Given the picker open
  open();
  openAdvancedAt("read");
  fireEvent.click(screen.getByTestId("allow-add"));

  // When Enter is pressed
  fireEvent.keyDown(document, { key: "Enter" });

  // Then the picker is still there
  expect(screen.getByTestId("allow-add-menu")).toBeTruthy();
});

test("Given the picker open When the page outside the permissions is clicked Then it closes", () => {
  // Given the picker open
  open();
  openAdvancedAt("read");
  fireEvent.click(screen.getByTestId("allow-add"));

  // When the name box is pressed
  fireEvent.mouseDown(screen.getByTestId("allow-name"));

  // Then the picker is gone
  expect(screen.queryByTestId("allow-add-menu")).toBeNull();
});

test("Given the picker open When a chip in the permissions is pressed Then it stays open", () => {
  // Given the picker open
  open();
  openAdvancedAt("read");
  fireEvent.click(screen.getByTestId("allow-add"));

  // When a chip beside it is pressed
  fireEvent.mouseDown(screen.getByTestId("allow-chip-activity"));

  // Then the picker is still there
  expect(screen.getByTestId("allow-add-menu")).toBeTruthy();
});

test("Given Read only picked When every permission is removed Then the empty hint shows and Allow is disabled", () => {
  // Given Read only picked with Advanced open
  open();
  openAdvancedAt("read");

  // When each permission is removed
  for (const n of READ) fireEvent.click(screen.getByLabelText(`Remove ${n}`));

  // Then nothing is in and Allow cannot be clicked
  expect(screen.getByText("Nothing in yet. Pick a level or add a permission.")).toBeTruthy();
  expect(allow().textContent).toBe("Allow");
  expect(allow().disabled).toBe(true);
});

test("Given Read only with four permissions removed When Allow is clicked Then the label and the end page say one permission", async () => {
  // Given Read only with all but factory_status removed
  open();
  openAdvancedAt("read");
  for (const n of READ.slice(1)) fireEvent.click(screen.getByLabelText(`Remove ${n}`));
  expect(allow().textContent).toBe("Allow 1 permission");

  // When the owner allows
  fireEvent.click(allow());

  // Then the end page counts one permission
  expect((await screen.findByTestId("allow-allowed")).textContent).toContain("with 1 permission, until 2 Dec.");
});

test("Given Advanced open When it is clicked again Then the permissions are hidden", () => {
  // Given Advanced open
  open();
  openAdvancedAt("read");

  // When Advanced is clicked again
  fireEvent.click(screen.getByTestId("allow-advanced"));

  // Then the permission field is gone
  expect(screen.getByTestId("allow-advanced").getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByTestId("allow-field")).toBeNull();
});

test.each([
  [1, "1 day", "until 3 Nov"],
  [7, "7 days", "until 9 Nov"],
  [30, "30 days", "until 2 Dec"],
  [90, "90 days", "until 31 Jan"],
])("Given a request on 2 Nov When %i days is chosen Then it reads %j and the expiry shows %j", (d, label, until) => {
  // Given a request shown on 2 Nov
  open();

  // When that preset is chosen
  const preset = screen.getByTestId(`allow-expiry-${d}`);
  fireEvent.click(preset);

  // Then it is checked, carries its day text and the heading shows its end date
  expect(preset.textContent).toBe(label);
  expect(preset.getAttribute("aria-checked")).toBe("true");
  expect(screen.getByText(until)).toBeTruthy();
});

test("Given Full access with one override removed When Allow is clicked Then the end page counts the overrides left", async () => {
  // Given Full access with accept_head removed
  open();
  openAdvancedAt("full");
  fireEvent.click(screen.getByLabelText("Remove accept_head"));

  // When the owner allows
  fireEvent.click(allow());

  // Then the end page names 13 permissions and 2 overrides
  expect((await screen.findByTestId("allow-allowed")).textContent).toContain("As Claude Code, with 13 permissions (2 overrides), until 2 Dec.");
});

test("Given Read and write plus one override When Allow is clicked Then the end page says one override", async () => {
  // Given Read and write with end_work_item added
  open();
  openAdvancedAt("write");
  fireEvent.click(screen.getByTestId("allow-add"));
  fireEvent.click(menuItem("end_work_item"));

  // When the owner allows
  fireEvent.click(allow());

  // Then the end page names 12 permissions and 1 override
  expect((await screen.findByTestId("allow-allowed")).textContent).toContain("with 12 permissions (1 override), until 2 Dec.");
});

test("Given an answer that is not taken When Deny is clicked Then the card stays to choose again", async () => {
  // Given a card whose answers are not taken
  let settle: (taken: boolean) => void = () => {};
  open(() => new Promise<boolean>((resolve) => (settle = resolve)));

  // When the owner denies and the answer comes back not taken
  fireEvent.click(screen.getByTestId("allow-deny"));
  expect(screen.getByTestId<HTMLButtonElement>("allow-deny").disabled).toBe(true);
  settle(false);

  // Then Deny can be clicked again and no end page shows
  await expect.poll(() => screen.getByTestId<HTMLButtonElement>("allow-deny").disabled).toBe(false);
  expect(screen.queryByTestId("allow-denied")).toBeNull();
});

test("Given Read only sent and its answer pending When Read and write and a new name are picked Then the confirmation shows what was sent", async () => {
  // Given Read only allowed as Claude Code, with the answer held back
  const sent: AllowAnswer[] = [];
  let take: (taken: boolean) => void = () => {};
  open((answer) => {
    sent.push(answer);
    return new Promise<boolean>((resolve) => (take = resolve));
  });
  fireEvent.click(screen.getByTestId("allow-level-read"));
  fireEvent.click(allow());

  // When Read and write and another name are picked before the answer is taken
  fireEvent.click(screen.getByTestId("allow-level-write"));
  fireEvent.change(screen.getByTestId("allow-name"), { target: { value: "Someone else" } });
  take(true);

  // Then the confirmation names the sent name and the five read permissions
  const confirmation = await screen.findByTestId("allow-allowed");
  expect(sent).toEqual([{ allow: true, name: "Claude Code", tools: READ, days: 30 }]);
  expect(confirmation.textContent).toContain("As Claude Code, with 5 permissions,");
});
