import { UnexpectedResponseError, type Api } from "../api";
import type { StationFiles } from "../issueTypes";
import type { SaveBy } from "../types";

/** A factory's station files as Go's server answers them, and how a save reaches the definition. */
export interface LoadedStationFiles {
  files: StationFiles;
  saveBy: SaveBy;
}

/** Loads each station's file of a factory (`GET /api/factories/{key}/stations`); rejects on anything but its files. */
export async function fetchStationFiles(key: string, api: Pick<Api, "getStations">): Promise<LoadedStationFiles> {
  const failed = (why: string | number) => new Error(`stations of factory '${key}' failed to load: ${why}`);
  const result = await api.getStations(key).catch((err: unknown) => {
    throw err instanceof UnexpectedResponseError ? failed(err.status) : err;
  });
  if (result.kind === "not-found") throw failed(404);
  if (result.kind === "offline") throw failed("offline");
  return { files: { stations: result.files.stations }, saveBy: result.files.saveBy };
}
