import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { StationFileWire } from "../types";
import { StationEditPanel } from "./StationEditPanel";

afterEach(cleanup);

const REVIEW: StationFileWire = {
  name: "review",
  path: "factories/full/stations/review.md",
  frontMatter: { tools: ["read_pr"], next: { pass: "merge", changes: "build" } },
  prompt: "Review it.\n",
  raw: "---\ntools: [read_pr]\nnext: { pass: merge, changes: build }\n---\nReview it.\n",
};

const mount = (file: StationFileWire = REVIEW) => {
  const onChange = vi.fn();
  render(
    <StationEditPanel
      file={file}
      view={{ raw: false, promptEdit: false, allTools: false, connect: false }}
      targets={["build", "merge", "end"]}
      spawnTargets={["build", "merge"]}
      factoryModel="claude-sonnet-5-5"
      problems={[]}
      onView={vi.fn()}
      onChange={onChange}
      onPrompt={vi.fn()}
      onRaw={vi.fn()}
      onDelete={vi.fn()}
      onClose={vi.fn()}
    />,
  );
  return onChange;
};

describe("outcome names", () => {
  it("Given outcomes pass and changes When pass is typed as changes Then it warns and keeps pass on blur", () => {
    // Given
    const onChange = mount();
    const pass = screen.getByTestId("fe-outcome-pass") as HTMLInputElement;

    // When
    fireEvent.change(pass, { target: { value: "changes" } });
    const warning = screen.getByTestId("fe-msg-outcome-pass").textContent;
    fireEvent.blur(pass);

    // Then
    expect([warning, onChange.mock.calls, pass.value]).toEqual(["changes is already an exit; pass keeps its name", [], "pass"]);
  });

  it("Given outcome pass When it is retargeted to end Then next leads pass to end", () => {
    // Given
    const onChange = mount();

    // When
    fireEvent.change(screen.getByTestId("fe-next-pass"), { target: { value: "end" } });

    // Then
    expect(onChange).toHaveBeenCalledWith({ next: { pass: "end", changes: "build" } });
  });
});

describe("tools", () => {
  it("Given read_pr When Edit is switched on Then the tools keep the listed order", () => {
    // Given
    const onChange = mount();

    // When
    fireEvent.click(screen.getByTestId("fe-tool-Edit"));

    // Then
    expect(onChange).toHaveBeenCalledWith({ tools: ["Edit", "read_pr"] });
  });

  it("Given read_pr alone When it is switched off Then tools is removed", () => {
    // Given
    const onChange = mount();

    // When
    fireEvent.click(screen.getByTestId("fe-tool-read_pr"));

    // Then
    expect(onChange).toHaveBeenCalledWith({ tools: undefined });
  });
});

describe("model", () => {
  it("Given a station without a model When the panel shows Then the model field shows the factory's model", () => {
    // Given
    mount();

    // When reading the field
    // Then
    expect((screen.getByTestId("fe-model") as HTMLInputElement).placeholder).toBe("claude-sonnet-5-5");
  });
});
