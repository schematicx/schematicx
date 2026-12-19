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
  it("Given a station with waits_for and no prompt When the panel renders Then it offers Go's waits and no agent fields", () => {
    // Given / When
    render(
      <StationEditPanel
        file={{ ...file({ waits_for: "pr_merged", next: "end" }), prompt: "" }} title="Hold" terminal={false} targets={["end"]} connectOpen={false}
        onToggleConnect={vi.fn()} allTools={false} onShowAllTools={vi.fn()} onChange={vi.fn()} raw={false} onTab={vi.fn()}
        onRawCommit={() => null} promptEdit={false} onPromptEdit={vi.fn()} onPromptChange={vi.fn()} onClose={vi.fn()} onDelete={vi.fn()}
      />,
    );

    // Then
    expect(optionValues("fe-waits_for")).toEqual(["pr_merged", "person_approval", "person_reply"]);
    expect(screen.queryByTestId("fe-time_limit")).toBeNull();
    expect(screen.queryByTestId("fe-starts-on")).toBeNull();
  });

  it("Given an agent station When the panel renders Then it draws Go's keys and none of the old label, role, workspace or terminal", () => {
    // Given / When
    mount({ starts_on: { manual: true } });

    // Then
    expect(["fe-starts-on", "fe-model", "fe-provider", "fe-time_limit", "fe-max_visits"].map((id) => screen.queryByTestId(id) !== null)).toEqual([true, true, true, true, true]);
    expect(["fe-label", "fe-role", "fe-workspace", "fe-terminal", "fe-time_limit_minutes"].map((id) => screen.queryByTestId(id))).toEqual([null, null, null, null, null]);
  });
});

describe("time_limit", () => {
  it("Given a time limit of 30m When the user clears the input Then onChange receives undefined", () => {
    // Given
    const onChange = mount({ time_limit: "30m" });

    // When
    fireEvent.change(control("fe-time_limit"), { target: { value: "" } });

    // Then
    expect(onChange).toHaveBeenCalledWith({ time_limit: undefined });
  });

  it("Given a time limit When the user types whitespace only Then onChange receives undefined", () => {
    // Given
    const onChange = mount({ time_limit: "30m" });

    // When
    fireEvent.change(control("fe-time_limit"), { target: { value: "   " } });

    // Then
    expect(onChange).toHaveBeenCalledWith({ time_limit: undefined });
  });

  it("Given no time limit When the user types 2h Then onChange receives the duration as written", () => {
    // Given
    const onChange = mount({});

    // When
    fireEvent.change(control("fe-time_limit"), { target: { value: "2h" } });

    // Then
    expect(onChange).toHaveBeenCalledWith({ time_limit: "2h" });
  });
});

describe("max_visits", () => {
  it("Given max_visits 3 When the user types text that is not a number Then onChange receives undefined", () => {
    // Given
    const onChange = mount({ max_visits: 3 });

    // When
    fireEvent.change(control("fe-max_visits"), { target: { value: "abc" } });

    // Then
    expect(onChange).toHaveBeenCalledWith({ max_visits: undefined });
  });

  it("Given no max_visits When the user types 4 Then onChange receives the number 4", () => {
    // Given
    const onChange = mount({});

    // When
    fireEvent.change(control("fe-max_visits"), { target: { value: "4" } });

    // Then
    expect(onChange).toHaveBeenCalledWith({ max_visits: 4 });
  });
});

describe("provider and model", () => {
  it("Given provider codex When the user picks the empty choice Then onChange receives provider undefined", () => {
    // Given
    const onChange = mount({ provider: "codex" });

    // When
    fireEvent.change(control("fe-provider"), { target: { value: "" } });

    // Then
    expect(onChange).toHaveBeenCalledWith({ provider: undefined });
  });

  it("Given a provider that is not among the options When the panel renders Then the menu still shows it as an option", () => {
    // Given / When
    mount({ provider: "custom" });

    // Then
    expect(control("fe-provider").value).toBe("custom");
    expect(optionValues("fe-provider")).toContain("custom");
  });

  it("Given no model When the user types one Then onChange receives it", () => {
    // Given
    const onChange = mount({});

    // When
    fireEvent.change(control("fe-model"), { target: { value: "claude-opus-5-5" } });

    // Then
    expect(onChange).toHaveBeenCalledWith({ model: "claude-opus-5-5" });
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
  it("Given the end When the panel renders Then the glyph is ■", () => {
    mount({}, { terminal: true });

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
  it("Given an agent with no triggers When an issue label bugs is added Then the station text starts on label bugs", () => {
    // Given
    render(<EditableStation start={{ time_limit: "10m" }} />);

    // When
    fireEvent.click(screen.getByTestId("fe-add-issue"));
    fireEvent.change(screen.getByTestId("fe-label-add-0"), { target: { value: "bugs" } });
    fireEvent.keyDown(screen.getByTestId("fe-label-add-0"), { key: "Enter" });

    // Then
    expect(parseStation(rawText())).toEqual({ frontMatter: { time_limit: "10m", starts_on: { label: "bugs" } }, prompt: "Do it." });
  });

  it("Given an agent that starts on manual only When that trigger is removed Then the station text has no starts_on", () => {
    // Given
    render(<EditableStation start={{ starts_on: { manual: true }, time_limit: "10m" }} />);

    // When
    fireEvent.click(screen.getByTestId("fe-trigger-remove-0"));

    // Then
    expect(rawText()).not.toContain("starts_on");
  });

  it("Given an agent on a schedule When the cron is edited Then onChange receives the new schedule with manual kept", () => {
    // Given
    const onChange = mount({ starts_on: { schedule: "0 6 * * 1", manual: true } });

    // When
    fireEvent.change(control("fe-cron-0"), { target: { value: "0 9 * * *" } });

    // Then
    expect(onChange).toHaveBeenCalledWith({ starts_on: { schedule: "0 9 * * *", manual: true } });
  });

  it("Given an agent that starts on manual When the panel renders Then it offers a label and a schedule but not a second manual", () => {
    // Given / When
    mount({ starts_on: { manual: true } });

    // Then
    expect(screen.getByTestId("fe-add-issue")).toBeTruthy();
    expect(screen.getByTestId("fe-add-schedule")).toBeTruthy();
    expect(screen.queryByTestId("fe-add-manual")).toBeNull();
  });

  it("Given a label-used-twice problem on label intake When the panel renders Then the intake chip is flagged with the message", () => {
    // Given
    const problem = { station: "build", key: "starts_on", label: "intake", rule: "label-used-twice", severity: "error" as const, message: "label intake also starts station triage" };

    // When
    mount({ starts_on: { label: "intake" } }, { problems: [problem] });

    // Then
    expect(screen.getByTestId("fe-label-0-intake").classList.contains("bad")).toBe(true);
    expect(screen.getByTestId("fe-msg-label-intake").textContent).toBe("label intake also starts station triage");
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
