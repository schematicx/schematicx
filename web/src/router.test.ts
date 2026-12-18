import { expect, test } from "vitest";
import { parseRoute } from "./router";

test("Given the old client's agent address When parsed Then it names the work item and the station's numbered agent", () => {
  // Given
  const hash = "#work-item/118/agent/review/2/back=activity";

  // When
  const route = parseRoute(hash);

  // Then
  expect([route.id, route.agent, route.params, [...route.flags]]).toEqual(["118", { station: "review", number: 2 }, { back: "activity" }, []]);
});

test("Given an agent= address When parsed Then it names no numbered agent", () => {
  // Given
  const hash = "#work-item/w-13/agent=build";

  // When
  const route = parseRoute(hash);

  // Then
  expect([route.id, route.agent, route.params]).toEqual(["w-13", undefined, { agent: "build" }]);
});
