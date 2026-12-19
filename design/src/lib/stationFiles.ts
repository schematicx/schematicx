import type { StationFiles } from "../types";

/** Loads each station's file of a factory in route order; rejects when the engine answers anything but 2xx. */
export async function fetchStationFiles(key: string, fetcher: typeof fetch = fetch): Promise<StationFiles> {
  const response = await fetcher(`/api/factories/${encodeURIComponent(key)}/stations`);
  if (!response.ok) throw new Error(`stations of factory '${key}' failed to load: ${response.status}`);
  return (await response.json()) as StationFiles;
}
