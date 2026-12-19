import { describe, expect, it } from "vitest";
import { buildingHash, overviewHash, overviewRouteFromHash } from "./overviewRoute";

describe("overviewRouteFromHash", () => {
  it("Given a hash without a factory segment When parsed Then the factory is null", () => {
    // Given the hash "#overview"
    const hash = "#overview";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.factory).toBeNull();
  });

  it("Given a hash with an empty factory value When parsed Then the factory is null", () => {
    // Given the hash "#overview/factory="
    const hash = "#overview/factory=";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.factory).toBeNull();
  });

  it("Given a percent-encoded factory key When parsed Then the key is decoded", () => {
    // Given the hash "#overview/factory=a%2Fb"
    const hash = "#overview/factory=a%2Fb";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.factory).toBe("a/b");
  });

  it("Given a factory key with a malformed escape When parsed Then the key is returned as written", () => {
    // Given the hash "#overview/factory=%E0%A4%A"
    const hash = "#overview/factory=%E0%A4%A";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.factory).toBe("%E0%A4%A");
  });

  it("Given a hash that does not start with overview When parsed Then the route is null", () => {
    // Given the hash "#settings/factory=core"
    const hash = "#settings/factory=core";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route).toBeNull();
  });
});

describe("overviewHash", () => {
  it("Given a factory key When the hash is built Then it is the factory hash", () => {
    // Given the factory core
    const factory = "core";

    // When its map's hash is written
    const hash = overviewHash(factory);

    // Then
    expect(hash).toBe("#overview/factory=core");
  });

  it("Given a key with a slash When the hash is built and parsed Then it reads back the same key", () => {
    // Given the hash overviewHash("a/b")
    const hash = overviewHash("a/b");

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.factory).toBe("a/b");
  });
});

describe("overviewRouteFromHash zoom", () => {
  it("Given a hash without a zoom segment When parsed Then the zoom is null", () => {
    // Given the hash "#overview/factory=full"
    const hash = "#overview/factory=full";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.zoom).toBeNull();
  });

  it("Given factory=full and zoom=80 When parsed Then the factory is full and the zoom is 80", () => {
    // Given the hash "#overview/factory=full/zoom=80"
    const hash = "#overview/factory=full/zoom=80";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route).toEqual({ factory: "full", zoom: 80, station: null, edit: false, promptEdit: false, raw: false, allTools: false, connect: false, line: null, problems: false, draft: null, saved: false });
  });

  it.each([
    ["500", 200],
    ["30", 50],
  ])("Given zoom=%s outside 50 to 200 When parsed Then the zoom is clamped to %i", (value, clamped) => {
    // Given the hash `#overview/factory=full/zoom=${value}`
    const hash = `#overview/factory=full/zoom=${value}`;

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.zoom).toBe(clamped);
  });

  it.each(["abc", "", "1.5", "-20", "12px"])("Given zoom=%s, not an integer When parsed Then the zoom is null", (value) => {
    // Given the hash `#overview/zoom=${value}`
    const hash = `#overview/zoom=${value}`;

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.zoom).toBeNull();
  });
});

describe("buildingHash", () => {
  it("Given a fitted building When the hash is built Then it is #overview without a zoom segment", () => {
    // Given a fitted building, which has no zoom
    const zoom = null;

    // When the hash is built
    const hash = buildingHash(zoom);

    // Then it is #overview
    expect(hash).toBe("#overview");
  });

  it.each([100, 130])("Given a zoom of %i When the hash is built and parsed Then it is #overview/zoom=%i and reads back the zoom", (zoom) => {
    // Given the hash of the building at the zoom
    const hash = buildingHash(zoom);

    // When it is parsed
    const route = overviewRouteFromHash(hash);

    // Then it names the zoom and no factory
    expect(hash).toBe(`#overview/zoom=${zoom}`);
    expect(route?.factory).toBeNull();
    expect(route?.zoom).toBe(zoom);
  });
});

describe("overviewHash zoom", () => {
  it("Given a factory and a zoom of 130 When the hash is built and parsed Then it reads back the factory and 130", () => {
    // Given
    const hash = overviewHash("core", 130);

    // When
    const route = overviewRouteFromHash(hash);

    // Then
    expect(hash).toBe("#overview/factory=core/zoom=130");
    expect(route).toEqual({ factory: "core", zoom: 130, station: null, edit: false, promptEdit: false, raw: false, allTools: false, connect: false, line: null, problems: false, draft: null, saved: false });
  });

  it("Given no factory and a zoom of 80 When the hash is built Then it is #overview/zoom=80", () => {
    // Given no factory and a zoom of 80
    const zoom = 80;

    // When the map's hash is written
    const hash = overviewHash(null, zoom);

    // Then
    expect(hash).toBe("#overview/zoom=80");
  });
});

describe("overviewRouteFromHash station", () => {
  it("Given a hash without a station segment When parsed Then the station is null", () => {
    // Given the hash "#overview/factory=full"
    const hash = "#overview/factory=full";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.station).toBeNull();
  });

  it("Given factory=full and station=triage When parsed Then the station is triage", () => {
    // Given the hash "#overview/factory=full/station=triage"
    const hash = "#overview/factory=full/station=triage";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route).toEqual({ factory: "full", zoom: null, station: "triage", edit: false, promptEdit: false, raw: false, allTools: false, connect: false, line: null, problems: false, draft: null, saved: false });
  });

  it("Given an empty station value When parsed Then the station is null", () => {
    // Given the hash "#overview/station="
    const hash = "#overview/station=";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.station).toBeNull();
  });
});

describe("overviewHash station", () => {
  it("Given a factory, a zoom and a station When the hash is built and parsed Then it reads back all three", () => {
    // Given
    const hash = overviewHash("full", 80, "triage");

    // When
    const route = overviewRouteFromHash(hash);

    // Then
    expect(hash).toBe("#overview/factory=full/zoom=80/station=triage");
    expect(route).toEqual({ factory: "full", zoom: 80, station: "triage", edit: false, promptEdit: false, raw: false, allTools: false, connect: false, line: null, problems: false, draft: null, saved: false });
  });

  it("Given a station with a slash When the hash is built and parsed Then it reads back the same station", () => {
    // Given the hash overviewHash(null, null, "a/b")
    const hash = overviewHash(null, null, "a/b");

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.station).toBe("a/b");
  });
});

describe("overviewHash edit", () => {
  it("Given edit mode with Build's prompt open as text When the hash is built and read Then it reads back edit, station and prompt", () => {
    // Given edit mode on Full with Build's prompt open
    const hash = overviewHash("full", null, "build", { promptEdit: true });

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect([hash, route]).toEqual([
      "#overview/factory=full/edit/station=build/prompt=edit",
      { factory: "full", zoom: null, station: "build", edit: true, promptEdit: true, raw: false, allTools: false, connect: false, line: null, problems: false, draft: null, saved: false },
    ]);
  });

  it("Given edit mode with Build's Raw tab When the hash is built and read Then it reads back the Raw tab", () => {
    // Given edit mode on Full with Build's Raw tab
    const hash = overviewHash("full", null, "build", { raw: true });

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect([hash, route?.raw]).toEqual(["#overview/factory=full/edit/station=build/tab=raw", true]);
  });

  it("Given tab=raw without the edit segment When the hash is read Then the map is not in edit mode and shows no Raw tab", () => {
    // Given the map's hash with a Raw tab but no edit
    const hash = "#overview/factory=full/station=build/tab=raw";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect([route?.edit, route?.raw]).toEqual([false, false]);
  });
});

describe("tools=all and connect", () => {
  it("Given Build's panel with every tool and the connect menu When writing and reading its hash Then both are kept", () => {
    // Given Build's edit panel with every tool and the connect menu open
    const hash = overviewHash("full", null, "build", { allTools: true, connect: true });

    // When reading it back
    const route = overviewRouteFromHash(hash);

    // Then
    expect([hash, route?.allTools, route?.connect]).toEqual(["#overview/factory=full/edit/station=build/tools=all/connect", true, true]);
  });

  it("Given tools=all and connect without the edit segment When the hash is read Then neither shows", () => {
    // Given a map hash with the edit-only segments
    const hash = "#overview/factory=full/station=build/tools=all/connect";

    // When reading it
    const route = overviewRouteFromHash(hash);

    // Then
    expect([route?.allTools, route?.connect]).toEqual([false, false]);
  });
});

describe("overviewHash line", () => {
  it("Given edit mode with the Merge to Build line selected When the hash is built and read Then it reads back that line", () => {
    // Given edit mode on Full with the line from merge to build selected
    const hash = overviewHash("full", null, null, { line: "merge>build" });

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect([hash, route?.line]).toEqual(["#overview/factory=full/edit/line=merge,build", "merge>build"]);
  });

  it("Given an edit hash with line=merge:build When the hash is read Then the Merge to Build line is selected", () => {
    // Given the design's form of the line segment, ends joined by a colon
    const hash = "#overview/factory=full/edit/line=merge:build";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.line).toBe("merge>build");
  });

  it("Given line=merge,build without the edit segment When the hash is read Then no line is selected", () => {
    // Given the map itself with a line segment
    const hash = "#overview/factory=full/line=merge,build";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.line).toBeNull();
  });

  it("Given a line value without two station names When the hash is read Then no line is selected", () => {
    // Given a line segment naming one station
    const hash = "#overview/factory=full/edit/line=merge";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.line).toBeNull();
  });
});

describe("overviewRouteFromHash with a find", () => {
  it("Given a find beside a zoom When parsed Then the factory is null and the zoom is read", () => {
    // Given a find whose text looks like other segments
    const hash = "#overview/zoom=80/find=factory%3Dfull%2Fzoom%3D50";

    // When it is read
    const route = overviewRouteFromHash(hash);

    // Then
    expect(route?.factory).toBeNull();
    expect(route?.zoom).toBe(80);
  });
});

describe("overviewRouteFromHash editor menus and drafts", () => {
  it("Given an edit hash with the problems menu and draft=add When read Then it names the open menu and the draft", () => {
    // Given
    const hash = "#overview/factory=core/edit/draft=add/menu=problems";

    // When
    const route = overviewRouteFromHash(hash);

    // Then
    expect([route?.problems, route?.draft]).toEqual([true, "add"]);
  });

  it("Given the same segments outside edit mode When read Then neither the menu nor the draft is named", () => {
    // Given
    const hash = "#overview/factory=core/draft=add/menu=problems";

    // When
    const route = overviewRouteFromHash(hash);

    // Then
    expect([route?.problems, route?.draft]).toEqual([false, null]);
  });
});
