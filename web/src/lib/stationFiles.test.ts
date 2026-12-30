import { describe, expect, it } from "vitest";
import { createApi } from "../api";
import { stationFiles } from "../fixtures/oldDefinitions";
import { strictFetch } from "./strictFetch";
import { fetchStationFiles } from "./stationFiles";

const TORN = { name: "build", path: "factories/torn/stations/build.md", raw: "---\nnext: end\n", problem: "front matter has no closing --- line" };

const server = () =>
  createApi(
    strictFetch({
      "GET /api/factories/core/stations": { status: 200, body: { ...stationFiles("core"), saveBy: "pull_request" } },
      "GET /api/factories/minimal/stations": { status: 200, body: { ...stationFiles("minimal"), saveBy: "folder" } },
      "GET /api/factories/docs/stations": { status: 404, body: { error: "no factory docs in the definition" } },
      "GET /api/factories/a%2Fb/stations": { status: 200, body: { stations: [], broken: [], saveBy: "folder" } },
      "GET /api/factories/torn/stations": { status: 200, body: { stations: [], broken: [TORN], saveBy: "folder" } },
    }),
  );

describe("fetchStationFiles", () => {
  it("Given a server with core When fetching the core stations Then it returns the parsed files in route order and how a save goes", async () => {
    // Given
    const api = server();

    // When
    const { files, saveBy } = await fetchStationFiles("core", api);

    // Then
    expect(files.stations.map((f) => f.name)).toEqual(["triage", "spec", "spec_review", "plan", "build", "review", "fix", "merge"]);
    expect([files.stations[0]!.path, saveBy]).toEqual(["factories/core/stations/triage.md", "pull_request"]);
  });

  it("Given a server with minimal saved into its folder When fetching the minimal stations Then it returns that factory's files and folder", async () => {
    // Given
    const api = server();

    // When
    const { files, saveBy } = await fetchStationFiles("minimal", api);

    // Then
    expect([files.stations.map((f) => f.name), files.stations[0]!.path, saveBy]).toEqual([["triage", "build", "review", "merge"], "factories/minimal/stations/triage.md", "folder"]);
  });

  it("Given a server without docs When fetching an unknown factory Then it rejects naming it", async () => {
    // Given
    const api = server();

    // When
    const result = fetchStationFiles("docs", api);

    // Then
    await expect(result).rejects.toThrow("docs");
  });

  it("Given a key with a slash When fetching Then the key is encoded in the path", async () => {
    // Given
    const api = server();

    // When
    const { files } = await fetchStationFiles("a/b", api);

    // Then
    expect(files.stations).toEqual([]);
  });

  it("Given a factory with a broken station file When fetching its stations Then it returns the broken file with its text and problem", async () => {
    // Given
    const api = server();

    // When
    const { broken } = await fetchStationFiles("torn", api);

    // Then
    expect(broken).toEqual([TORN]);
  });
});
