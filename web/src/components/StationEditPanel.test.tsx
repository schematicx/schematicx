import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { updateStation } from "../lib/draftMap";
import { parseStation } from "../lib/stationText";
import type { StationFile } from "../issueTypes";
import { StationEditPanel } from "./StationEditPanel";

afterEach(cleanup);

const file = (frontMatter: Record<string, unknown>): StationFile => ({
  name: "build", path: "factories/f/stations/build.md", frontMatter, prompt: "Do it.", raw: "",
});

const mount = (frontMatter: Record<string, unknown>, extra: Partial<Parameters<typeof StationEditPanel>[0]> = {}) => {
  const onChange = vi.fn();
  render(
    <StationEditPanel
      file={file(frontMatter)} title="Build" terminal={false} targets={["review", "done"]} connectOpen={false}
      onToggleConnect={vi.fn()} allTools={false} onShowAllTools={vi.fn()} onChange={onChange} raw={false} onTab={vi.fn()}
      onRawCommit={() => null} promptEdit={false} onPromptEdit={vi.fn()} onPromptChange={vi.fn()} onClose={vi.fn()}
      onDelete={vi.fn()} {...extra}
    />,
  );
  return onChange;
};
const control = (id: string) => screen.getByTestId(id) as HTMLInputElement & HTMLSelectElement;
const optionValues = (id: string) => Array.from(control(id).options).map((o) => o.value);

describe("station kind", () => {
  it("Given a station with terminal true When the panel renders Then it offers the terminal menu and no role field", () => {
    mount({ terminal: true });

    expect(control("fe-terminal").value).toBe("true");
    expect(screen.queryByTestId("fe-role")).toBeNull();
  });
});

describe("terminal menu", () => {
  it("Given an agent that starts on manual When the panel renders Then it draws no entry field", () => {
    // Given / When
    mount({ starts_on: ["manual"] });

    // Then
    expect(screen.getByTestId("fe-label")).toBeTruthy();
    expect(screen.queryByTestId("fe-entry")).toBeNull();
  });

  it("Given a terminal station When the user picks false for terminal Then onChange receives terminal undefined", () => {
    const onChange = mount({ terminal: true });

    fireEvent.change(control("fe-terminal"), { target: { value: "false" } });

    expect(onChange).toHaveBeenCalledWith({ terminal: undefined });
  });
});

describe("number fields", () => {
  it("Given a time limit of 30 When the user clears the input Then onChange receives undefined", () => {
    const onChange = mount({ time_limit_minutes: 30 });

    fireEvent.change(control("fe-time_limit_minutes"), { target: { value: "" } });

    expect(onChange).toHaveBeenCalledWith({ time_limit_minutes: undefined });
  });

  it("Given a time limit When the user types whitespace only Then onChange receives undefined", () => {
    const onChange = mount({ time_limit_minutes: 30 });

    fireEvent.change(control("fe-time_limit_minutes"), { target: { value: "   " } });

    expect(onChange).toHaveBeenCalledWith({ time_limit_minutes: undefined });
  });

  it("Given a time limit When the user types text that is not a number Then onChange receives undefined", () => {
    const onChange = mount({ time_limit_minutes: 30 });

    fireEvent.change(control("fe-time_limit_minutes"), { target: { value: "abc" } });

    expect(onChange).toHaveBeenCalledWith({ time_limit_minutes: undefined });
  });

  it("Given a time limit When the user types a number too large to be finite Then onChange receives undefined", () => {
    const onChange = mount({ time_limit_minutes: 30 });

    fireEvent.change(control("fe-time_limit_minutes"), { target: { value: "1e999" } });

    expect(onChange).toHaveBeenCalledWith({ time_limit_minutes: undefined });
  });

  it("Given a time limit When the user types 45 Then onChange receives the number 45", () => {
    const onChange = mount({});

    fireEvent.change(control("fe-time_limit_minutes"), { target: { value: "45" } });

    expect(onChange).toHaveBeenCalledWith({ time_limit_minutes: 45 });
  });
});

describe("generic menu fields", () => {
  it("Given a role of review When the user picks the empty choice Then onChange receives role undefined", () => {
    const onChange = mount({ role: "review" });

    fireEvent.change(control("fe-role"), { target: { value: "" } });

    expect(onChange).toHaveBeenCalledWith({ role: undefined });
  });

  it("Given an agent without a role When the user picks merge Then onChange receives role merge", () => {
    const onChange = mount({});

    fireEvent.change(control("fe-role"), { target: { value: "merge" } });

    expect(onChange).toHaveBeenCalledWith({ role: "merge" });
  });

  it("Given a role that is not among the options When the panel renders Then the menu still shows it as an option", () => {
    mount({ role: "custom" });

    expect(control("fe-role").value).toBe("custom");
    expect(optionValues("fe-role")).toContain("custom");
  });
});

describe("tools", () => {
  it("Given tools Write and Read When the user ticks Grep Then the list keeps the canonical order", () => {
    const onChange = mount({ tools: ["Write", "Read"] });

    fireEvent.click(control("fe-tool-Grep"));

    expect(onChange).toHaveBeenCalledWith({ tools: ["Read", "Grep", "Write"] });
  });

  it("Given an unknown tool and Read When the user ticks Grep Then the unknown tool goes after the known ones", () => {
    const onChange = mount({ tools: ["mystery", "Read"] });

    fireEvent.click(control("fe-tool-Grep"));

    expect(onChange).toHaveBeenCalledWith({ tools: ["Read", "Grep", "mystery"] });
  });

  it("Given Read as the only tool When the user unticks it Then onChange receives tools undefined", () => {
    const onChange = mount({ tools: ["Read"] });

    fireEvent.click(control("fe-tool-Read"));

    expect(onChange).toHaveBeenCalledWith({ tools: undefined });
  });
});

describe("header glyph", () => {
  it("Given a terminal station When the panel renders Then the glyph is ■", () => {
    mount({ terminal: true }, { terminal: true });

    expect(document.querySelector(".fe-glyph")?.textContent).toBe("■");
  });

  it("Given a station that is not terminal When the panel renders Then the glyph is ◆", () => {
    mount({});

    expect(document.querySelector(".fe-glyph")?.textContent).toBe("◆");
  });
});

function EditableStation({ start }: { start: Record<string, unknown> }) {
  const [frontMatter, setFrontMatter] = useState(start);
  const [raw, setRaw] = useState(false);
  return (
    <StationEditPanel
      file={file(frontMatter)} title="Build" terminal={false} targets={["review", "done"]} connectOpen={false}
      onToggleConnect={vi.fn()} allTools={false} onShowAllTools={vi.fn()} raw={raw} onTab={setRaw}
      onChange={(patch) => setFrontMatter(updateStation({ stations: [file(frontMatter)] }, "build", patch).stations[0]!.frontMatter)}
      onRawCommit={() => null} promptEdit={false} onPromptEdit={vi.fn()} onPromptChange={vi.fn()} onClose={vi.fn()} onDelete={vi.fn()}
    />
  );
}
const rawText = () => {
  fireEvent.click(screen.getByTestId("fe-tab-raw"));
  return control("fe-raw").value;
};

describe("starts_on", () => {
  it("Given an agent with no triggers When an issue trigger with label bugs is added Then the station text starts on issue label bugs", () => {
    // Given
    render(<EditableStation start={{ time_limit_minutes: 10 }} />);

    // When
    fireEvent.click(screen.getByTestId("fe-add-issue"));
    fireEvent.change(screen.getByTestId("fe-label-add-0"), { target: { value: "bugs" } });
    fireEvent.keyDown(screen.getByTestId("fe-label-add-0"), { key: "Enter" });

    // Then
    const text = rawText();
    expect(text).toContain("starts_on:\n  - {issue: {labels: [bugs]}}\n");
    expect(parseStation(text)).toEqual({ frontMatter: { time_limit_minutes: 10, starts_on: [{ issue: { labels: ["bugs"] } }] }, prompt: "Do it." });
  });

  it("Given an agent that starts on manual only When that trigger is removed Then the station text has no starts_on", () => {
    // Given
    render(<EditableStation start={{ starts_on: ["manual"], time_limit_minutes: 10 }} />);

    // When
    fireEvent.click(screen.getByTestId("fe-trigger-remove-0"));

    // Then
    expect(rawText()).not.toContain("starts_on");
  });

  it("Given an agent on a schedule When the cron is edited Then onChange receives the new schedule in place", () => {
    // Given
    const onChange = mount({ starts_on: [{ schedule: "0 6 * * 1" }, "manual"] });

    // When
    fireEvent.change(control("fe-cron-0"), { target: { value: "0 9 * * *" } });

    // Then
    expect(onChange).toHaveBeenCalledWith({ starts_on: [{ schedule: "0 9 * * *" }, "manual"] });
  });

  it("Given an agent that starts on manual When the panel renders Then it offers issue and schedule triggers but not a second manual", () => {
    // Given / When
    mount({ starts_on: ["manual"] });

    // Then
    expect(screen.getByTestId("fe-add-issue")).toBeTruthy();
    expect(screen.getByTestId("fe-add-schedule")).toBeTruthy();
    expect(screen.queryByTestId("fe-add-manual")).toBeNull();
  });

  it("Given a label-used-twice problem on label intake When the panel renders Then the intake chip is flagged with the message and the other chip is not", () => {
    // Given
    const problem = { station: "build", key: "starts_on", label: "intake", rule: "label-used-twice", severity: "error" as const, message: "Label intake is used twice" };

    // When
    mount({ starts_on: [{ issue: { labels: ["intake", "bugs"] } }] }, { problems: [problem] });

    // Then
    expect(screen.getByTestId("fe-label-0-intake").classList.contains("bad")).toBe(true);
    expect(screen.getByTestId("fe-label-0-bugs").classList.contains("bad")).toBe(false);
    expect(screen.getByTestId("fe-msg-label-intake").textContent).toBe("Label intake is used twice");
    expect(screen.queryByTestId("fe-msg-starts_on")).toBeNull();
  });
});

describe("outcomes", () => {
  it("Given an outcome whose target is not a known station When the panel renders Then the target is still an option", () => {
    mount({ next: "ghost" });

    expect(control("fe-next-next").value).toBe("ghost");
    expect(optionValues("fe-next-next")).toEqual(["ghost", "review", "done"]);
  });

  it("Given an outcome whose target is a known station When the panel renders Then no extra option is added", () => {
    mount({ next: "review" });

    expect(optionValues("fe-next-next")).toEqual(["review", "done"]);
  });
});
