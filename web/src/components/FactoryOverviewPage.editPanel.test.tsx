import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { addStation } from "../lib/draftMap";
import type { StationFiles } from "../issueTypes";
import { FactoryOverviewPage } from "./FactoryOverviewPage";
import { files, mountEditable, nothingStored, respond, setupEditable, setupOverview, station, worldSnapshot } from "./FactoryOverviewPage.testkit";

setupOverview();

describe("Factory overview edit mode", () => {
  setupEditable();

  const edgesDrawn =() => [...document.querySelectorAll("svg.edges path[data-edge]")].map((p) => p.getAttribute("data-edge")).sort();
  const loadedEdit = async (served: StationFiles) => {
    mountEditable(vi.fn(() => respond(served)) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));
    await waitFor(() => expect(station("spec_review").textContent).toContain("waits for pr_merged"));
  };

  it("Given the core draft When edit mode loads Then spec_review reads waits for pr_merged and the Done card reads terminal", async () => {
    // Given
    const served = files();

    // When
    await loadedEdit(served);

    // Then
    expect(station("spec_review").querySelector(".station-meta")!.textContent).toBe("waits for pr_merged");
    expect(station("done").querySelector(".station-meta")!.textContent).toBe("terminal");
  });

  it("Given the core draft in edit mode When the Done card is clicked Then the panel opens on Done with no properties and no delete", async () => {
    // Given
    await loadedEdit(files());

    // When
    fireEvent.click(station("done"));

    // Then
    const panel = screen.getByTestId("station-panel");
    expect(panel.querySelector(".panel-name")!.textContent).toBe("Done");
    expect(screen.queryByTestId("fe-properties")).toBeNull();
    expect(screen.queryByTestId("fe-delete")).toBeNull();
  });

  it("Given the core draft When edit mode loads Then the entry and review cards list their settings", async () => {
    // Given
    const served = files();

    // When
    await loadedEdit(served);

    // Then
    expect(station("triage").querySelector(".station-meta")!.textContent).toBe("entry · read-only · 10m");
    expect(station("review").querySelector(".station-meta")!.textContent).toBe("read-only · 20m");
  });

  it("Given the unchanged draft When edit mode loads Then the edges equal the live ones and no ticket chips show", async () => {
    // Given
    const live = worldSnapshot(["overview"]);
    const { unmount } = render(<FactoryOverviewPage snapshot={live} onSelect={vi.fn()} factoryKey="core" api={nothingStored} />);
    const liveEdges = edgesDrawn();
    unmount();

    // When
    await loadedEdit(files());

    // Then the old world's done is Go's end
    expect(edgesDrawn()).toEqual(liveEdges.map((e) => e!.replace(">done", ">end")).sort());
    expect(document.querySelectorAll("[data-testid^='chip-']").length).toBe(0);
  });

  it("Given the core draft When + Add is clicked Then station-1 shows selected with its tools and 1 station changed", async () => {
    // Given
    await loadedEdit(files());

    // When
    fireEvent.click(screen.getByTestId("fe-add"));

    // Then
    expect(station("station-1").classList.contains("on")).toBe(true);
    expect(window.location.hash).toBe("#overview/factory=core/edit/station=station-1");
    expect((screen.getByTestId("fe-tool-Read") as HTMLInputElement).checked).toBe(true);
    expect((screen.getByTestId("fe-tool-Grep") as HTMLInputElement).checked).toBe(true);
    expect((screen.getByTestId("fe-tool-Glob") as HTMLInputElement).checked).toBe(true);
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given a station just added When its model is edited Then the field shows the new model", async () => {
    // Given
    await loadedEdit(files());
    fireEvent.click(screen.getByTestId("fe-add"));

    // When
    fireEvent.change(screen.getByTestId("fe-model"), { target: { value: "claude-opus-5-5" } });

    // Then
    expect((screen.getByTestId("fe-model") as HTMLInputElement).value).toBe("claude-opus-5-5");
  });

  it("Given a station just added When the Raw tab is opened Then the file shows the three tools", async () => {
    // Given
    await loadedEdit(files());
    fireEvent.click(screen.getByTestId("fe-add"));

    // When
    fireEvent.click(screen.getByTestId("fe-tab-raw"));

    // Then
    expect((screen.getByTestId("fe-raw") as HTMLTextAreaElement).value).toBe(
      "---\ntools:\n  - Read\n  - Grep\n  - Glob\n---\n",
    );
  });

  it("Given the core draft When + Add is clicked twice Then station-1 and station-2 show and 2 stations changed", async () => {
    // Given
    await loadedEdit(files());

    // When
    fireEvent.click(screen.getByTestId("fe-add"));
    fireEvent.click(screen.getByTestId("fe-add"));

    // Then
    expect(station("station-1")).toBeTruthy();
    expect(station("station-2").classList.contains("on")).toBe(true);
    expect(screen.getByTestId("fe-changes").textContent).toBe("2 stations changed");
  });

  it("Given a draft that has station-1 When + Add is clicked Then the new station is station-2", async () => {
    // Given
    const loaded = files();
    await loadedEdit(addStation(loaded, "core"));

    // When
    fireEvent.click(screen.getByTestId("fe-add"));

    // Then
    expect(station("station-2").classList.contains("on")).toBe(true);
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given the core draft When + Add is clicked Then the existing cards keep their positions", async () => {
    // Given
    await loadedEdit(files());
    const position = (name: string) => (station(name) as HTMLElement).style.cssText;
    const before = ["triage", "build", "done"].map(position);

    // When
    fireEvent.click(screen.getByTestId("fe-add"));

    // Then
    expect(["triage", "build", "done"].map(position)).toEqual(before);
  });

  it("Given a draft whose plan next is review When edit mode loads Then the plan edge goes to review instead of build", async () => {
    // Given
    const served = files();
    const edited: StationFiles = {
      ...served,
      stations: served.stations.map((s) => (s.name === "plan" ? { ...s, frontMatter: { ...s.frontMatter, next: "review" } } : s)),
    };

    // When
    await loadedEdit(edited);

    // Then
    const drawn = edgesDrawn();
    expect(drawn).toContain("plan>review");
    expect(drawn).not.toContain("plan>build");
  });

  const openReviewPanel = async () => {
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));
    fireEvent.click(screen.getByTestId("station-review"));
    await screen.findByTestId("fe-properties");
  };

  it("Given the review panel in edit mode When the provider is changed to codex Then the field and the count follow", async () => {
    // Given
    await openReviewPanel();

    // When
    fireEvent.change(screen.getByTestId("fe-provider"), { target: { value: "codex" } });

    // Then
    expect((screen.getByTestId("fe-provider") as HTMLSelectElement).value).toBe("codex");
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given a provider changed to codex When it is set back to none Then the count returns to 0 stations changed", async () => {
    // Given
    await openReviewPanel();
    fireEvent.change(screen.getByTestId("fe-provider"), { target: { value: "codex" } });

    // When
    fireEvent.change(screen.getByTestId("fe-provider"), { target: { value: "" } });

    // Then
    expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed");
  });

  it("Given the review panel When the time limit is set to the value it has Then the count stays at 0 stations changed", async () => {
    // Given
    await openReviewPanel();

    // When
    fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "20m" } });

    // Then
    expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed");
  });

  it("Given the review panel When the time limit is changed to 45m Then the card meta reads 45m", async () => {
    // Given
    await openReviewPanel();

    // When
    fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "45m" } });

    // Then
    expect(station("review").querySelector(".station-meta")!.textContent).toBe("read-only · 45m");
  });

  const toolBoxes = () => screen.queryAllByTestId(/^fe-tool-/) as HTMLInputElement[];

  it("Given the review panel When the Edit tool is checked Then it is checked and the count reads 1 station changed", async () => {
    // Given
    await openReviewPanel();

    // When
    fireEvent.click(screen.getByTestId("fe-tool-Edit"));

    // Then
    expect((screen.getByTestId("fe-tool-Edit") as HTMLInputElement).checked).toBe(true);
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given the review panel When the Grep tool is unchecked Then it is unchecked and the count reads 1 station changed", async () => {
    // Given
    await openReviewPanel();

    // When
    fireEvent.click(screen.getByTestId("fe-tool-Grep"));

    // Then
    expect((screen.getByTestId("fe-tool-Grep") as HTMLInputElement).checked).toBe(false);
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given a tool toggled on When it is toggled off again Then the count returns to 0 stations changed", async () => {
    // Given
    await openReviewPanel();
    fireEvent.click(screen.getByTestId("fe-tool-Edit"));

    // When
    fireEvent.click(screen.getByTestId("fe-tool-Edit"));

    // Then
    expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed");
  });

  it("Given a tool toggled off When it is toggled on again Then the count returns to 0 stations changed", async () => {
    // Given
    await openReviewPanel();
    fireEvent.click(screen.getByTestId("fe-tool-Read"));

    // When
    fireEvent.click(screen.getByTestId("fe-tool-Read"));

    // Then
    expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed");
  });

  it("Given the review panel Then only six tools show with a button naming the remaining ones", async () => {
    // Given / When
    await openReviewPanel();

    // Then
    expect(toolBoxes().map((b) => b.getAttribute("data-testid"))).toEqual(
      ["Read", "Grep", "Glob", "Edit", "Write", "Bash"].map((t) => `fe-tool-${t}`),
    );
    expect(screen.getByTestId("fe-more-tools").textContent).toBe("+ 14 more tools");
  });

  it("Given the review panel When the more tools button is clicked Then every tool shows and the button is gone", async () => {
    // Given
    await openReviewPanel();

    // When
    fireEvent.click(screen.getByTestId("fe-more-tools"));

    // Then
    expect(toolBoxes()).toHaveLength(20);
    expect(screen.getByTestId("fe-tool-list_issues")).toBeTruthy();
    expect(screen.queryByTestId("fe-more-tools")).toBeNull();
  });

  const typePrompt = (text: string) => fireEvent.change(screen.getByTestId("fe-prompt-text"), { target: { value: text } });

  it("Given the review panel When Edit is clicked, the prompt typed and Done clicked Then the rendered prompt shows the new text", async () => {
    // Given
    await openReviewPanel();

    // When
    fireEvent.click(screen.getByTestId("fe-prompt-edit"));
    typePrompt("Check the **diff** carefully.");
    fireEvent.click(screen.getByTestId("fe-prompt-toggle"));

    // Then
    expect(screen.queryByTestId("fe-prompt-text")).toBeNull();
    expect(screen.getByTestId("fe-prompt").textContent).toBe("Check the diff carefully.");
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given the review panel When Edit is clicked Then the text area holds the prompt and the route has prompt-edit", async () => {
    // Given
    await openReviewPanel();

    // When
    fireEvent.click(screen.getByTestId("fe-prompt-edit"));

    // Then
    expect((screen.getByTestId("fe-prompt-text") as HTMLTextAreaElement).value).toBe("Review the pull request against the spec.\n");
    expect(window.location.hash).toBe("#overview/factory=core/edit/station=review/prompt=edit");
  });

  it("Given the prompt text area open When Done is clicked Then the route drops prompt-edit", async () => {
    // Given
    await openReviewPanel();
    fireEvent.click(screen.getByTestId("fe-prompt-edit"));

    // When
    fireEvent.click(screen.getByTestId("fe-prompt-toggle"));

    // Then
    expect(window.location.hash).toBe("#overview/factory=core/edit/station=review");
  });

  it("Given the route ending in prompt-edit When the page mounts Then the text area shows", async () => {
    // Given
    window.location.hash = "#overview/factory=core/edit/station=review/prompt=edit";

    // When
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    await screen.findByTestId("fe-prompt-text");

    // Then
    expect(screen.queryByTestId("fe-prompt")).toBeNull();
  });

  it("Given an edited review prompt When another station is opened Then its prompt and the review front matter are unchanged", async () => {
    // Given
    await openReviewPanel();
    fireEvent.click(screen.getByTestId("fe-prompt-edit"));
    typePrompt("Something else.");
    fireEvent.click(screen.getByTestId("fe-prompt-toggle"));
    const buildPrompt = files().stations.find((s) => s.name === "build")!.prompt;

    // When
    fireEvent.click(screen.getByTestId("station-build"));

    // Then
    expect(screen.getByTestId("fe-prompt").textContent).toBe(buildPrompt.trim());
    fireEvent.click(screen.getByTestId("station-review"));
    expect((screen.getByTestId("fe-tool-Grep") as HTMLInputElement).checked).toBe(true);
    expect((screen.getByTestId("fe-time_limit") as HTMLInputElement).value).toBe("20m");
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given the review prompt typed to an empty string When Done is clicked Then the rendered prompt is empty", async () => {
    // Given
    await openReviewPanel();
    fireEvent.click(screen.getByTestId("fe-prompt-edit"));

    // When
    typePrompt("");
    fireEvent.click(screen.getByTestId("fe-prompt-toggle"));

    // Then
    expect(screen.getByTestId("fe-prompt").textContent).toBe("");
  });

  it("Given the route #overview/factory=core/edit/station=review/all-tools When the page mounts Then every tool shows", async () => {
    // Given
    window.location.hash = "#overview/factory=core/edit/station=review/tools=all";

    // When
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    await screen.findByTestId("fe-properties");

    // Then
    expect(toolBoxes()).toHaveLength(20);
  });

  it("Given an agent station panel Then it draws Go's keys and none of the old ones or kind, retries, max_open or max_awaiting_approval", async () => {
    // Given / When
    await openReviewPanel();

    // Then
    for (const key of ["starts-on", "model", "provider", "time_limit", "max_visits"]) {
      expect(screen.getByTestId(`fe-${key}`)).toBeTruthy();
    }
    for (const key of ["label", "role", "workspace", "time_limit_minutes", "kind", "entry", "retries", "max_open", "max_awaiting_approval", "waits_for"]) {
      expect(screen.queryByTestId(`fe-${key}`)).toBeNull();
    }
    expect(screen.getByTestId("fe-path").textContent).toBe("factories/core/stations/review.md");
  });

  it("Given a wait station panel Then it offers the waits_for menu and no time limit", async () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));
    fireEvent.click(screen.getByTestId("station-spec_review"));

    // When
    await screen.findByTestId("fe-properties");

    // Then
    expect((screen.getByTestId("fe-waits_for") as HTMLSelectElement).value).toBe("pr_merged");
    expect(screen.queryByTestId("fe-time_limit")).toBeNull();
  });

  it("Given a station panel open When it renders Then the edit control is a button and not a plain label", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);

    // When
    fireEvent.click(screen.getByTestId("station-review"));

    // Then
    const edit = screen.getByTestId("station-panel-edit");
    expect(edit.tagName).toBe("BUTTON");
    expect(screen.getAllByRole("button", { name: /Edit this station/ })).toContain(edit);
    expect(document.querySelector("span.panel-edit")).toBeNull();
  });

  it("Given a station panel open When Edit this station is clicked Then edit mode opens with that station selected", () => {
    // Given
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("station-review"));

    // When
    fireEvent.click(screen.getByTestId("station-panel-edit"));

    // Then
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Core floor›Editing");
    expect(screen.getByTestId("station-review").classList.contains("on")).toBe(true);
    expect(window.location.hash).toBe("#overview/factory=core/edit/station=review");
  });

  const openPanel = async (name: string) => {
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    fireEvent.click(screen.getByTestId("edit-floor"));
    // A panel mounted by the files arriving outside act can run its mount effects after the first keystroke and undo it.
    await waitFor(() => expect((screen.getByTestId("fe-add") as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByTestId(`station-${name}`));
    await screen.findByTestId("fe-properties");
  };

  it("Given the review panel Then each outcome has a name, a target menu and a remove button", async () => {
    // Given / When
    await openPanel("review");

    // Then
    expect((screen.getByTestId("fe-outcome-pass") as HTMLInputElement).value).toBe("pass");
    expect((screen.getByTestId("fe-next-pass") as HTMLSelectElement).value).toBe("merge");
    expect((screen.getByTestId("fe-next-changes") as HTMLSelectElement).value).toBe("fix");
    expect(screen.getByTestId("fe-remove-pass")).toBeTruthy();
  });

  it("Given the review panel When the outcome pass is renamed to ok and the field loses focus Then the map label and the count follow", async () => {
    // Given
    await openPanel("review");
    fireEvent.change(screen.getByTestId("fe-outcome-pass"), { target: { value: "ok" } });

    // When
    fireEvent.blur(screen.getByTestId("fe-outcome-pass"));

    // Then
    expect(await screen.findByTestId("fe-outcome-ok")).toBeTruthy();
    expect(await screen.findByTestId("edge-label-ok")).toBeTruthy();
    await waitFor(() => expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed"));
  });

  it("Given the review panel When pass is retargeted to build Then the map draws review to build instead of review to merge", async () => {
    // Given
    await openPanel("review");

    // When
    fireEvent.change(screen.getByTestId("fe-next-pass"), { target: { value: "build" } });

    // Then
    expect(edgesDrawn()).toContain("review>build");
    expect(edgesDrawn()).not.toContain("review>merge");
  });

  it("Given the review panel When the outcome pass is removed Then its line leaves the map and the other stays", async () => {
    // Given
    await openPanel("review");

    // When
    fireEvent.click(screen.getByTestId("fe-remove-pass"));

    // Then
    expect(edgesDrawn()).not.toContain("review>merge");
    expect(edgesDrawn()).toContain("review>fix");
    expect(screen.queryByTestId("fe-outcome-pass")).toBeNull();
  });

  it("Given the review panel When pass is renamed to the existing name changes and the field loses focus Then both outcomes stay and keep their targets", async () => {
    // Given
    await openPanel("review");
    fireEvent.change(screen.getByTestId("fe-outcome-pass"), { target: { value: "changes" } });

    // When
    fireEvent.blur(screen.getByTestId("fe-outcome-pass"));

    // Then
    await waitFor(() => expect((screen.getByTestId("fe-next-changes") as HTMLSelectElement).value).toBe("fix"));
    await waitFor(() => expect((screen.getByTestId("fe-next-pass") as HTMLSelectElement).value).toBe("merge"));
    await waitFor(() => expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed"));
  });

  it("Given the review panel When pass is typed key by key into changes and the field loses focus Then no outcome is renamed", async () => {
    // Given
    await openPanel("review");
    const field = screen.getByTestId("fe-outcome-pass");
    for (const typed of ["c", "ch", "cha", "chan", "chang", "change", "changes"]) fireEvent.change(field, { target: { value: typed } });

    // When
    fireEvent.blur(field);

    // Then
    await waitFor(() => expect((screen.getByTestId("fe-outcome-pass") as HTMLInputElement).value).toBe("pass"));
    await waitFor(() => expect(screen.queryByTestId("fe-outcome-change")).toBeNull());
    await waitFor(() => expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed"));
  });

  it("Given the review panel When the pass field holds the existing name changes Then a warning names the taken exit", async () => {
    // Given
    await openPanel("review");

    // When
    fireEvent.change(screen.getByTestId("fe-outcome-pass"), { target: { value: "changes" } });

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-msg-outcome-pass").textContent).toBe("changes is already an exit; pass keeps its name"));
  });

  it("Given pass was refused the existing name changes When the field loses focus Then the warning stays", async () => {
    // Given
    await openPanel("review");
    fireEvent.change(screen.getByTestId("fe-outcome-pass"), { target: { value: "changes" } });

    // When
    fireEvent.blur(screen.getByTestId("fe-outcome-pass"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-msg-outcome-pass").textContent).toBe("changes is already an exit; pass keeps its name"));
  });

  it("Given the review panel When ok is typed into pass and Enter is pressed Then the outcome is renamed to ok", async () => {
    // Given
    await openPanel("review");
    fireEvent.change(screen.getByTestId("fe-outcome-pass"), { target: { value: "ok" } });

    // When
    fireEvent.keyDown(screen.getByTestId("fe-outcome-pass"), { key: "Enter" });

    // Then
    expect(((await screen.findByTestId("fe-next-ok")) as HTMLSelectElement).value).toBe("merge");
  });

  it("Given the review panel When connect is opened Then it lists the other stations and not review itself", async () => {
    // Given
    await openPanel("review");

    // When
    fireEvent.click(screen.getByTestId("fe-connect"));

    // Then
    expect(screen.getByTestId("fe-connect-menu")).toBeTruthy();
    expect(screen.getByTestId("fe-connect-build")).toBeTruthy();
    expect(screen.queryByTestId("fe-connect-review")).toBeNull();
  });

  it("Given the review panel When connecting to build Then an outcome named outcome targets build and the map draws the line", async () => {
    // Given
    await openPanel("review");
    fireEvent.click(screen.getByTestId("fe-connect"));

    // When
    fireEvent.click(screen.getByTestId("fe-connect-build"));

    // Then
    expect((screen.getByTestId("fe-next-outcome") as HTMLSelectElement).value).toBe("build");
    expect(edgesDrawn()).toContain("review>build");
    expect(screen.queryByTestId("fe-connect-menu")).toBeNull();
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given an added station connected from review When it is deleted Then the map and the changes count follow at each step", async () => {
    // Given
    await openPanel("review");
    fireEvent.click(screen.getByTestId("fe-add"));
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
    fireEvent.click(station("review"));
    await screen.findByTestId("fe-properties");
    fireEvent.click(screen.getByTestId("fe-connect"));
    fireEvent.click(screen.getByTestId("fe-connect-station-1"));
    expect(edgesDrawn()).toContain("review>station-1");
    expect(screen.getByTestId("fe-changes").textContent).toBe("2 stations changed");
    fireEvent.click(station("station-1"));
    await screen.findByTestId("fe-delete");

    // When
    fireEvent.click(screen.getByTestId("fe-delete"));

    // Then
    expect(screen.queryByTestId("station-station-1")).toBeNull();
    expect(screen.queryByTestId("station-panel")).toBeNull();
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given build that others point to When it is deleted Then their lines stay as unconnected lines and the other cards remain", async () => {
    // Given
    await openPanel("build");
    const before = edgesDrawn();

    // When
    fireEvent.click(screen.getByTestId("fe-delete"));

    // Then
    expect(screen.queryByTestId("station-build")).toBeNull();
    for (const name of ["triage", "spec", "plan", "review", "fix", "merge", "done"]) expect(station(name)).toBeTruthy();
    const after = edgesDrawn();
    expect(after).toContain("plan>build");
    expect(after).toContain("merge>build");
    expect(after).toContain("triage>build");
    expect(after).toEqual(before.filter((e) => !e?.startsWith("build>")));
  });

  it("Given a live station When it is deleted Then fe-changes counts it", async () => {
    // Given
    await openPanel("fix");

    // When
    fireEvent.click(screen.getByTestId("fe-delete"));

    // Then
    expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed");
  });

  it("Given the plan station with a single next When connecting to review Then it has the exits next and outcome", async () => {
    // Given
    await openPanel("plan");
    fireEvent.click(screen.getByTestId("fe-connect"));

    // When
    fireEvent.click(screen.getByTestId("fe-connect-review"));

    // Then
    expect((screen.getByTestId("fe-next-next") as HTMLSelectElement).value).toBe("build");
    expect((screen.getByTestId("fe-next-outcome") as HTMLSelectElement).value).toBe("review");
  });

  it("Given the plan station with a single next When its next is removed and review is connected Then review is its single next", async () => {
    // Given
    await openPanel("plan");
    fireEvent.click(screen.getByTestId("fe-remove-next"));
    fireEvent.click(screen.getByTestId("fe-connect"));

    // When
    fireEvent.click(screen.getByTestId("fe-connect-review"));

    // Then
    expect((screen.getByTestId("fe-next-next") as HTMLSelectElement).value).toBe("review");
    expect(screen.queryByTestId("fe-outcome-next")).toBeNull();
    expect(edgesDrawn()).toContain("plan>review");
  });

  it("Given the route #overview/factory=core/edit/station=review/connect When the page mounts Then the connect menu is open", async () => {
    // Given
    window.location.hash = "#overview/factory=core/edit/station=review/connect";

    // When
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    await screen.findByTestId("fe-properties");

    // Then
    expect(screen.getByTestId("fe-connect-menu")).toBeTruthy();
  });

  it("Given the review panel When the connect menu is opened Then the hash gains the connect segment", async () => {
    // Given
    await openPanel("review");

    // When
    fireEvent.click(screen.getByTestId("fe-connect"));

    // Then
    expect(window.location.hash).toBe("#overview/factory=core/edit/station=review/connect");
  });

  it("Given the review panel When more tools is clicked Then the hash gains the all-tools segment", async () => {
    // Given
    await openPanel("review");

    // When
    fireEvent.click(screen.getByTestId("fe-more-tools"));

    // Then
    expect(window.location.hash).toBe("#overview/factory=core/edit/station=review/tools=all");
  });

  const rawText = () => screen.getByTestId("fe-raw") as HTMLTextAreaElement;
  const typeRaw = (text: string) => {
    fireEvent.change(rawText(), { target: { value: text } });
    fireEvent.blur(rawText());
  };

  it("Given the review panel When the Raw tab is clicked Then the whole file shows and the route ends in raw", async () => {
    // Given
    await openPanel("review");

    // When
    fireEvent.click(screen.getByTestId("fe-tab-raw"));

    // Then
    expect(rawText().value).toBe(
      "---\ntools:\n  - Read\n  - Grep\ntime_limit: 20m\nnext:\n  pass: merge\n  changes: fix\n---\nReview the pull request against the spec.\n",
    );
    expect(screen.queryByTestId("fe-properties")).toBeNull();
    expect(window.location.hash).toBe("#overview/factory=core/edit/station=review/tab=raw");
  });

  it("Given the route ending in raw When the page mounts Then the Raw tab shows", async () => {
    // Given
    window.location.hash = "#overview/factory=core/edit/station=review/tab=raw";

    // When
    mountEditable(vi.fn(() => respond(files())) as unknown as typeof fetch);
    await screen.findByTestId("fe-raw");

    // Then
    expect(screen.queryByTestId("fe-properties")).toBeNull();
  });

  it("Given the Raw tab When Properties is clicked Then the controls return and the route drops raw", async () => {
    // Given
    await openPanel("review");
    fireEvent.click(screen.getByTestId("fe-tab-raw"));

    // When
    fireEvent.click(screen.getByTestId("fe-tab-properties"));

    // Then
    expect(screen.getByTestId("fe-properties")).toBeTruthy();
    expect(window.location.hash).toBe("#overview/factory=core/edit/station=review");
  });

  it("Given an edited prompt When the Raw tab is opened Then the file text ends with the new prompt", async () => {
    // Given
    await openPanel("review");
    fireEvent.click(screen.getByTestId("fe-prompt-edit"));
    fireEvent.change(screen.getByTestId("fe-prompt-text"), { target: { value: "Check the diff carefully.\n" } });
    fireEvent.click(screen.getByTestId("fe-prompt-toggle"));

    // When
    fireEvent.click(screen.getByTestId("fe-tab-raw"));

    // Then
    expect(rawText().value.endsWith("---\nCheck the diff carefully.\n")).toBe(true);
  });

  it("Given a changed Properties field When the Raw tab is opened Then the file text has the new value", async () => {
    // Given
    await openPanel("review");
    fireEvent.change(screen.getByTestId("fe-time_limit"), { target: { value: "45m" } });

    // When
    fireEvent.click(screen.getByTestId("fe-tab-raw"));

    // Then
    expect(rawText().value).toContain("time_limit: 45m\n");
  });

  it("Given a valid new max_visits typed in Raw When the field loses focus and Properties opens Then fe-max_visits shows it", async () => {
    // Given
    await openPanel("review");
    fireEvent.click(screen.getByTestId("fe-tab-raw"));

    // When
    typeRaw(rawText().value.replace("time_limit: 20m\n", "time_limit: 20m\nmax_visits: 4\n"));
    fireEvent.click(screen.getByTestId("fe-tab-properties"));

    // Then
    await waitFor(() => expect((screen.getByTestId("fe-max_visits") as HTMLInputElement).value).toBe("4"));
    await waitFor(() => expect(screen.getByTestId("fe-changes").textContent).toBe("1 station changed"));
    expect(screen.queryByTestId("fe-raw-error")).toBeNull();
  });

  it("Given a prompt typed in Raw When the field loses focus Then the rendered prompt shows it", async () => {
    // Given
    await openPanel("review");
    fireEvent.click(screen.getByTestId("fe-tab-raw"));

    // When
    typeRaw(rawText().value.replace("Review the pull request against the spec.", "Look at the tests."));
    fireEvent.click(screen.getByTestId("fe-tab-properties"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-prompt").textContent).toBe("Look at the tests."));
  });

  it("Given the Raw tab When it is focused and left without edits Then fe-changes stays at 0 stations changed", async () => {
    // Given
    await openPanel("review");
    fireEvent.click(screen.getByTestId("fe-tab-raw"));

    // When
    fireEvent.focus(screen.getByTestId("fe-raw"));
    fireEvent.blur(screen.getByTestId("fe-raw"));

    // Then
    await waitFor(() => expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed"));
  });

  it("Given an unclosed list on line 3 typed in Raw When the field loses focus Then the error names line 3 and the draft is unchanged", async () => {
    // Given
    await openPanel("review");
    fireEvent.click(screen.getByTestId("fe-tab-raw"));

    // When
    typeRaw("---\ntime_limit: 20m\ntools: [Read, Grep\n---\nBody\n");

    // Then
    expect(screen.getByTestId("fe-raw-error").textContent).toContain("Line 3");
    fireEvent.click(screen.getByTestId("fe-tab-properties"));
    expect((screen.getByTestId("fe-time_limit") as HTMLInputElement).value).toBe("20m");
    expect(screen.getByTestId("fe-changes").textContent).toBe("0 stations changed");
    expect(screen.getByTestId("fe-prompt").textContent).toBe("Review the pull request against the spec.");
  });

  it("Given unparseable text typed in Raw When Properties and then Raw are opened Then the typed text and its error remain", async () => {
    // Given
    await openPanel("review");
    fireEvent.click(screen.getByTestId("fe-tab-raw"));
    const unparseable = "---\nnext: [build\n---\nMy new prompt\n";
    typeRaw(unparseable);

    // When
    fireEvent.click(screen.getByTestId("fe-tab-properties"));
    fireEvent.click(screen.getByTestId("fe-tab-raw"));

    // Then
    expect(rawText().value).toBe(unparseable);
    expect(screen.getByTestId("fe-raw-error").textContent).toContain("Line 2");
  });

  it("Given unparseable text typed in Raw When Properties is opened Then the Properties tab shows the parse error", async () => {
    // Given
    await openPanel("review");
    fireEvent.click(screen.getByTestId("fe-tab-raw"));
    typeRaw("---\nnext: [build\n---\nMy new prompt\n");

    // When
    fireEvent.click(screen.getByTestId("fe-tab-properties"));

    // Then
    expect(screen.getByTestId("fe-raw-error").textContent).toContain("Raw text not applied");
  });
});
