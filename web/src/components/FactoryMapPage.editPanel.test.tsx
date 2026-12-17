import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { StationFileWire } from "../types";
import { editServer, FULL_FILES, mountEdit, setupMap, station } from "./FactoryMapPage.testkit";

setupMap();

const raw = (name: string) => {
  fireEvent.click(screen.getByTestId("fe-tab-raw"));
  const text = (screen.getByTestId("fe-raw") as HTMLTextAreaElement).value;
  fireEvent.click(screen.getByTestId("fe-tab-properties"));
  return { name, text };
};

const select = (id: string, value: string) => fireEvent.change(screen.getByTestId(id), { target: { value } });

/** Full's files with Build listing Bash. */
const BASH_BUILD: StationFileWire[] = FULL_FILES.map((f) =>
  f.name === "build" ? { ...f, frontMatter: { ...f.frontMatter, tools: ["Bash"] }, raw: "---\ntools: [Bash]\nnext: review\nspawns: [implement]\n---\nBuild it.\n" } : f,
);

describe("The edit panel's properties", () => {
  it("Given Build with Bash When its provider is set to codex Then Build's badge and the provider problem show before the dry run answers", async () => {
    // Given Build listing Bash, in edit mode
    const server = editServer({ files: BASH_BUILD });
    await mountEdit(server, "#overview/factory=full/edit/station=build");

    // When choosing codex
    select("fe-provider", "codex");

    // Then the badge and the message show, and no dry run was sent yet
    expect([screen.getByTestId("fe-badge-build").textContent, screen.getByTestId("fe-msg-tools").textContent, server.sent.length]).toEqual([
      "1",
      "provider codex runs read-only, so tools cannot list Bash",
      0,
    ]);
  });

  it("Given Build on codex When its provider is set back to claude Then its text has no provider key", async () => {
    // Given Build in edit mode, switched to codex
    await mountEdit(editServer(), "#overview/factory=full/edit/station=build");
    select("fe-provider", "codex");

    // When choosing claude, the provider a station runs on when it sets none
    select("fe-provider", "claude");

    // Then the file names no provider
    expect(raw("build").text).toBe("---\nnext: review\nspawns: [implement]\n---\nBuild it.\n");
  });

  it("Given Build When Edit is switched on and a time limit, model and max_visits are typed Then its text carries them", async () => {
    // Given Build in edit mode
    await mountEdit(editServer(), "#overview/factory=full/edit/station=build");

    // When setting the tool and the fields
    fireEvent.click(screen.getByTestId("fe-tool-Edit"));
    fireEvent.change(screen.getByTestId("fe-time-limit"), { target: { value: "90m" } });
    fireEvent.change(screen.getByTestId("fe-model"), { target: { value: "claude-opus-5-5" } });
    fireEvent.change(screen.getByTestId("fe-max-visits"), { target: { value: "3" } });
    select("fe-context", "resume");

    // Then the text is written in the keys' order
    expect(raw("build").text).toBe(
      "---\ntools: [Edit]\nnext: review\nspawns: [implement]\ncontext: resume\nmodel: claude-opus-5-5\ntime_limit: 90m\nmax_visits: 3\n---\nBuild it.\n",
    );
  });

  it("Given Build's panel When more tools is clicked Then every tool shows and the hash says tools=all", async () => {
    // Given Build's panel, showing six tools
    await mountEdit(editServer(), "#overview/factory=full/edit/station=build");

    // When showing them all
    fireEvent.click(screen.getByTestId("fe-more-tools"));

    // Then the last tool shows and no more-tools link is left
    expect([screen.queryByTestId("fe-tool-skip_subissue") !== null, screen.queryByTestId("fe-more-tools"), window.location.hash]).toEqual([
      true,
      null,
      "#overview/factory=full/edit/station=build/tools=all",
    ]);
  });

  it("Given Build's panel with every tool When the tools are listed Then none every agent has, nor report or finish, is offered", async () => {
    // Given Build's panel with every tool
    await mountEdit(editServer(), "#overview/factory=full/edit/station=build/tools=all");

    // When listing the tool switches
    const tools = screen.getAllByTestId(/^fe-tool-/).map((t) => t.getAttribute("data-testid")!.slice("fe-tool-".length));

    // Then
    expect(tools.filter((t) => ["Read", "Grep", "Glob", "report", "finish"].includes(t))).toEqual([]);
  });

  it("Given Triage leading to Build When Review is connected Then its exits become outcomes next and outcome and the map draws both", async () => {
    // Given Triage's connect menu
    await mountEdit(editServer(), "#overview/factory=full/edit/station=triage/connect");

    // When connecting Review
    fireEvent.click(screen.getByTestId("fe-connect-review"));

    // Then both exits are named, the menu is closed, and the line to Review is drawn
    expect([
      (screen.getByTestId("fe-next-next") as HTMLSelectElement).value,
      (screen.getByTestId("fe-next-outcome") as HTMLSelectElement).value,
      screen.queryByTestId("fe-connect-menu"),
      document.querySelector('[data-edge="triage>review"]') !== null,
    ]).toEqual(["build", "review", null, true]);
  });

  it("Given Review's outcomes When pass is renamed to ok and changes removed Then next is ok to Merge", async () => {
    // Given Review's panel
    await mountEdit(editServer(), "#overview/factory=full/edit/station=review");

    // When renaming pass and removing changes
    fireEvent.change(screen.getByTestId("fe-outcome-pass"), { target: { value: "ok" } });
    fireEvent.blur(screen.getByTestId("fe-outcome-pass"));
    fireEvent.click(screen.getByTestId("fe-remove-changes"));

    // Then
    expect(raw("review").text).toBe("---\nnext: { ok: merge }\n---\nReview it.\n");
  });

  it("Given Merge's conflict outcome When it is pointed at a station that does not exist Then the problem shows under next at once", async () => {
    // Given Merge's panel over Raw text naming buld
    await mountEdit(editServer(), "#overview/factory=full/edit/station=merge/tab=raw");

    // When conflict leads to buld
    fireEvent.change(screen.getByTestId("fe-raw"), { target: { value: "---\nnext: { merged: end, conflict: buld }\n---\nMerge it.\n" } });
    fireEvent.click(screen.getByTestId("fe-tab-properties"));

    // Then
    expect(screen.getByTestId("fe-msg-next").textContent).toBe("no station buld in factory full");
  });

  it("Given Build When its only exit is removed Then next is missing", async () => {
    // Given Build's panel
    await mountEdit(editServer(), "#overview/factory=full/edit/station=build");

    // When removing its exit
    fireEvent.click(screen.getByTestId("fe-remove-next"));

    // Then
    expect(screen.getByTestId("fe-msg-next").textContent).toBe("required key is missing");
  });

  it("Given Build's panel When Implement is removed from spawns and Review added Then spawns is Review", async () => {
    // Given Build's panel, spawning Implement
    await mountEdit(editServer(), "#overview/factory=full/edit/station=build");

    // When swapping Implement for Review
    fireEvent.click(screen.getByTestId("fe-spawns-remove-implement"));
    fireEvent.change(screen.getByTestId("fe-spawns-add"), { target: { value: "review" } });
    fireEvent.keyDown(screen.getByTestId("fe-spawns-add"), { key: "Enter" });

    // Then
    expect(raw("build").text).toBe("---\nnext: review\nspawns: [review]\n---\nBuild it.\n");
  });

  it("Given Build's panel When Build itself is typed into spawns Then it is not added", async () => {
    // Given Build's panel
    await mountEdit(editServer(), "#overview/factory=full/edit/station=build");

    // When typing build
    fireEvent.change(screen.getByTestId("fe-spawns-add"), { target: { value: "build" } });
    fireEvent.keyDown(screen.getByTestId("fe-spawns-add"), { key: "Enter" });

    // Then spawns is still Implement alone
    expect([...screen.getByTestId("fe-spawns").querySelectorAll(".fe-chip")].map((c) => c.getAttribute("data-testid"))).toEqual(["fe-spawns-implement"]);
  });

  it("Given an agent station When its panel shows Then no field for role, kind, terminal, retries, workspace or the open limits renders", async () => {
    // Given Build in edit mode
    await mountEdit(editServer(), "#overview/factory=full/edit/station=build/tools=all");

    // When reading its property names
    const keys = [...screen.getByTestId("fe-properties").querySelectorAll(".fe-key")].map((k) => k.textContent);

    // Then none of the removed keys is among them
    const removed = ["role", "kind", "terminal", "retries", "workspace", "max_open", "max_awaiting_approval"];
    expect(keys.filter((k) => removed.includes(k ?? ""))).toEqual([]);
  });
});

describe("A wait station's panel", () => {
  const WITH_WAIT: StationFileWire[] = [
    ...FULL_FILES,
    { name: "sign-off", path: "factories/full/stations/sign-off.md", frontMatter: { next: "merge", waits_for: "person_approval" }, prompt: "", raw: "---\nnext: merge\nwaits_for: person_approval\n---\n" },
  ];

  it("Given a wait station When its panel opens Then it shows next and waits_for only", async () => {
    // Given Sign off, waiting for a person's approval
    await mountEdit(editServer({ files: WITH_WAIT }));

    // When opening its panel
    fireEvent.click(station("sign-off"));

    // Then
    const keys = [...screen.getByTestId("fe-properties").querySelectorAll(":scope > .fe-row > .fe-key")].map((k) => k.textContent);
    expect([keys, screen.queryByTestId("fe-prompt"), (screen.getByTestId("fe-waits-for") as HTMLSelectElement).value]).toEqual([
      ["next", "waits_for"],
      null,
      "person_approval",
    ]);
  });

  it("Given a wait station When it waits for a merged pull request instead Then its text says pr_merged", async () => {
    // Given Sign off's panel
    await mountEdit(editServer({ files: WITH_WAIT }), "#overview/factory=full/edit/station=sign-off");

    // When choosing pr_merged
    select("fe-waits-for", "pr_merged");

    // Then
    expect(raw("sign-off").text).toBe("---\nnext: merge\nwaits_for: pr_merged\n---\n");
  });
});
