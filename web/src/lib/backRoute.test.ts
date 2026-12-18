import { describe, expect, it } from "vitest";
import { agentHash, agentRouteFromHash, backDefault, backFromHash, namesWorkItem, redirectedHash, withWorkItemSegment, workItemHash, workItemSegment, workItemSegmentFromHash, type BackPage } from "./backRoute";

describe("backFromHash", () => {
  it.each(["building", "floor", "issues", "prs", "activity"] as const)(
    "Given a work item hash with back=%s When read Then the page is %s",
    (page) => {
      // Given
      const hash = `#work-item/118/back=${page}`;

      // When
      const back = backFromHash(hash);

      // Then
      expect(back).toBe(page);
    },
  );

  it("Given a work item hash with an unknown back value When read Then the page is null", () => {
    // Given
    const hash = "#work-item/118/back=settings";

    // When
    const back = backFromHash(hash);

    // Then
    expect(back).toBeNull();
  });

  it("Given a work item hash with back=inbox from before the Inbox became a jump When read Then the page is null", () => {
    // Given
    const hash = "#work-item/57/back=inbox";

    // When
    const back = backFromHash(hash);

    // Then
    expect(back).toBeNull();
  });

  it("Given a work item hash without a back segment When read Then the page is null", () => {
    // Given
    const hash = "#work-item/118";

    // When
    const back = backFromHash(hash);

    // Then
    expect(back).toBeNull();
  });

  it("Given a work item hash with back=activity followed by a find segment When read Then the page is activity", () => {
    // Given
    const hash = "#work-item/118/back=activity/find=co";

    // When
    const back = backFromHash(hash);

    // Then
    expect(back).toBe("activity");
  });

  it("Given a back segment on a page other than a work item When read Then the page is null", () => {
    // Given
    const hash = "#activity/back=inbox";

    // When
    const back = backFromHash(hash);

    // Then
    expect(back).toBeNull();
  });
});

describe("workItemHash", () => {
  it("Given work item C-3 of issue 118 and no page When its hash is built Then it is #work-item/C-3", () => {
    // Given
    const workItem = { id: "7", ref: "C-3", number: 118 };

    // When
    const hash = workItemHash(workItem, null);

    // Then
    expect(hash).toBe("#work-item/C-3");
  });

  it("Given work item C-3 opened from Activity When its hash is built and read back Then it is #work-item/C-3/back=activity naming activity", () => {
    // Given
    const hash = workItemHash({ id: "7", ref: "C-3", number: 118 }, "activity");

    // When
    const back = backFromHash(hash);

    // Then
    expect([hash, back]).toEqual(["#work-item/C-3/back=activity", "activity"]);
  });

  it("Given work item F-2 without an issue opened from the building When its hash is built Then it is #work-item/F-2/back=building", () => {
    // Given
    const workItem = { id: "7", ref: "F-2" };

    // When
    const hash = workItemHash(workItem, "building");

    // Then
    expect(hash).toBe("#work-item/F-2/back=building");
  });

  it("Given an address with only the id 7 When its hash is built Then it is #work-item/w7", () => {
    // Given
    const address = { id: "7" };

    // When
    const hash = workItemHash(address, null);

    // Then
    expect(hash).toBe("#work-item/w7");
  });
});

describe("workItemSegment", () => {
  it("Given an address with only the id a/b c When its segment is built Then it is w and the encoded id, read back unchanged", () => {
    // Given
    const address = { id: "a/b c" };

    // When
    const segment = workItemSegment(address);

    // Then
    expect(segment).toBe("wa%2Fb%20c");
    expect(workItemSegmentFromHash(`#work-item/${segment}/back=floor`)).toBe(segment);
  });

  it("Given an address with the id 7 and issue 118 but no ref When its segment is built Then it is 118", () => {
    // Given
    const address = { id: "7", number: 118 };

    // When
    const segment = workItemSegment(address);

    // Then
    expect(segment).toBe("118");
  });
});

describe("workItemSegmentFromHash", () => {
  it.each([
    ["#work-item/C-3", "C-3"],
    ["#work-item/F-37/agent/review/1/back=floor", "F-37"],
    ["#work-item/118", "118"],
    ["#work-item/118/back=activity", "118"],
    ["#work-item/w7", "w7"],
    ["#work-item/w7/back=floor/find=co", "w7"],
  ])("Given the hash %s When its work item segment is read Then it is %s", (hash, expected) => {
    // Given / When
    const segment = workItemSegmentFromHash(hash);

    // Then
    expect(segment).toBe(expected);
  });

  it.each(["#work-item/w", "#work-item/0", "#work-item/abc", "#work-item/C-0", "#work-item/-3", "#work-item", "#issues/118"])(
    "Given the hash %s naming no work item When read Then it is null",
    (hash) => {
      // Given / When
      const segment = workItemSegmentFromHash(hash);

      // Then
      expect(segment).toBeNull();
    },
  );
});

describe("namesWorkItem", () => {
  const workItem = { id: "7", ref: "C-3", number: 57, links: [{ tracker: "github", key: "o/r#57" }] };

  it.each(["C-3", "57", "w7"])("Given work item C-3 of issue 57 and id 7 When the segment %s is matched Then it names the work item", (segment) => {
    // Given / When
    const named = namesWorkItem(workItem, segment);

    // Then
    expect(named).toBe(true);
  });

  it.each(["C-999", "C-30", "58", "w8"])("Given work item C-3 of issue 57 and id 7 When the segment %s is matched Then it names another", (segment) => {
    // Given / When
    const named = namesWorkItem(workItem, segment);

    // Then
    expect(named).toBe(false);
  });

  it("Given a work item whose id started-1 makes w<id> look like a ref When the segment wstarted-1 is matched Then it names the work item", () => {
    // Given
    const started = { id: "started-1", ref: "C-70" };

    // When
    const named = namesWorkItem(started, "wstarted-1");

    // Then
    expect(named).toBe(true);
  });

  it("Given a work item whose GitHub link is o/r#937 and no number When the segment 937 is matched Then it names the work item", () => {
    // Given
    const linked = { id: "9", ref: "F-37", links: [{ tracker: "github", key: "o/r#937" }] };

    // When
    const named = namesWorkItem(linked, "937");

    // Then
    expect(named).toBe(true);
  });
});

describe("withWorkItemSegment", () => {
  it("Given an old agent hash by issue number When its segment is replaced by C-3 Then every other segment is kept", () => {
    // Given
    const hash = "#work-item/57/agent/review/1/back=floor";

    // When
    const next = withWorkItemSegment(hash, "C-3");

    // Then
    expect(next).toBe("#work-item/C-3/agent/review/1/back=floor");
  });
});

describe("agentHash", () => {
  it("Given Review (2) of work item C-3 opened from a floor When its hash is built and read back Then it names review 2 and the floor", () => {
    // Given
    const hash = agentHash({ id: "7", ref: "C-3", number: 57 }, "floor", { station: "review", number: 2 });

    // When
    const route = agentRouteFromHash(hash);

    // Then
    expect(hash).toBe("#work-item/C-3/agent/review/2/back=floor");
    expect(route).toEqual({ station: "review", number: 2 });
    expect(backFromHash(hash)).toBe("floor");
  });
});

describe("agentRouteFromHash", () => {
  it.each([
    ["#work-item/57/agent/review/1", { station: "review", number: 1 }],
    ["#work-item/57/agent/spec_review/3/find=co", { station: "spec_review", number: 3 }],
    ["#work-item/57/agent/review", { station: "review", number: null }],
    ["#work-item/57/agent/review/back=issues", { station: "review", number: null }],
    ["#work-item/57/review", { station: "review", number: null }],
  ])("Given the hash %s When read Then it names %o", (hash, expected) => {
    // When
    const route = agentRouteFromHash(hash);

    // Then
    expect(route).toEqual(expected);
  });

  it("Given the older hash #work-item/57/spec%20review/back=floor When read Then it names the decoded station's newest agent", () => {
    // Given
    const hash = "#work-item/57/spec%20review/back=floor";

    // When
    const route = agentRouteFromHash(hash);

    // Then
    expect(route).toEqual({ station: "spec review", number: null });
  });

  it("Given the older hash #work-item/57/review%E0 with an undecodable station When read Then it is null", () => {
    // Given
    const hash = "#work-item/57/review%E0";

    // When
    const route = agentRouteFromHash(hash);

    // Then
    expect(route).toBeNull();
  });

  it.each(["#work-item/57", "#work-item/57/back=floor", "#work-item/57/agent/review/0", "#work-item/57/agent/review/x", "#work-item/57/agent", "#issues/agent/review/1"])(
    "Given the hash %s that names no agent When read Then it is null",
    (hash) => {
      // When
      const route = agentRouteFromHash(hash);

      // Then
      expect(route).toBeNull();
    },
  );
});

describe("redirectedHash", () => {
  it.each([
    ["#ticket/57", "#work-item/57"],
    ["#ticket/118/back=activity", "#work-item/118/back=activity"],
    ["#ticket/127/done-open", "#work-item/127/done-open"],
    ["#ticket/42/factory=bugs/find=co?from=inbox", "#work-item/42/factory=bugs/find=co?from=inbox"],
  ])("Given the old hash %s When redirected Then it is %s", (old, expected) => {
    // Given / When
    const hash = redirectedHash(old);

    // Then
    expect(hash).toBe(expected);
  });

  it.each(["#work-item/118", "#activity", "#tickets/1", ""])("Given the hash %s that is not an old work item hash When redirected Then it is null", (hash) => {
    // Given / When
    const next = redirectedHash(hash);

    // Then
    expect(next).toBeNull();
  });
});

describe("backDefault", () => {
  it.each([
    ["activity", "#activity"],
    ["issues", "#issues"],
    ["prs", "#prs"],
    ["building", "#overview"],
    ["floor", "#overview/factory=core"],
  ] as [BackPage, string][])("Given the page %s on floor core When its default hash is asked Then it is %s", (page, expected) => {
    // Given / When
    const hash = backDefault(page, "core");

    // Then
    expect(hash).toBe(expected);
  });

  it("Given a floor key that needs encoding When the floor's default hash is asked Then the key is encoded", () => {
    // Given / When
    const hash = backDefault("floor", "a/b");

    // Then
    expect(hash).toBe("#overview/factory=a%2Fb");
  });

  it("Given the floor page with no floor known When its default hash is asked Then it is the building", () => {
    // Given / When
    const hash = backDefault("floor", null);

    // Then
    expect(hash).toBe("#overview");
  });
});
