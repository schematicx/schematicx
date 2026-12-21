// The server's JSON is trusted to be the wire type in types.ts that its handler documents; it is not checked at run time.

// oxlint-disable-next-line typescript/no-unnecessary-type-parameters -- T is the wire type the caller expects
export async function readJson<T>(response: Response): Promise<T> {
  // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- the answer is trusted to be T, as said above
  return (await response.json()) as T;
}

// oxlint-disable-next-line typescript/no-unnecessary-type-parameters -- T is the wire type the caller expects
export function parseJson<T>(text: string): T {
  // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- the event's data is trusted to be T, as said above
  return JSON.parse(text) as T;
}
