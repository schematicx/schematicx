export type WorkItemStatus = 'running' | 'done' | 'failed';

/** One row of the Work items list. */
export interface WorkItemSummary {
  id: string;
  issue: number;
  title: string;
  repo: string;
  station: string;
  status: WorkItemStatus;
  /** Fixed string, e.g. "4m 12s"; only for running items. */
  elapsed?: string;
  /** Fixed string, e.g. "3 Dec 14:20". */
  started: string;
}

export interface ToolCall {
  name: string;
  arg: string;
  detail: string;
  state: 'ok' | 'running' | 'failed';
}

export type ChatEntry =
  | { kind: 'issue'; label: string; title: string; body: string }
  | { kind: 'message'; text: string }
  | { kind: 'tools'; tools: ToolCall[] }
  | { kind: 'thinking' }
  | { kind: 'done'; label: string; text: string }
  | { kind: 'failed'; label: string; text: string };

/** A work item with what its page and its agent's chat page show. */
export interface WorkItemDetail extends WorkItemSummary {
  /** Clock time the agent started, e.g. "14:20". */
  startTime: string;
  banner: { title: string; body: string };
  /** Timeline duration text, e.g. "4m 12s · now". */
  duration: string;
  chat: ChatEntry[];
}

/** A factory as GET /api/factories lists it. */
export interface Factory {
  key: string;
  name: string;
}

/** What starts work at a station; absent on the station when nothing does. */
export interface StartsOn {
  label?: string;
  schedule?: string;
  manual?: boolean;
}

/** One station of a factory's map. */
export interface MapStation {
  name: string;
  title: string;
  kind: 'agent' | 'wait';
  waitsFor?: string;
  startsOn?: StartsOn;
  /** The running and queued agents spawned at the station. */
  spawned: number;
}

/** One line of the map: `next` follows a station's next (to a station or "end"), `spawn` goes to a station it spawns. */
export interface MapEdge {
  from: string;
  to: string;
  outcome?: string;
  kind: 'next' | 'spawn';
}

/** One factory's map: its stations, lines and open work items (each at its station's name). */
export interface FactoryMap extends Factory {
  stations: MapStation[];
  edges: MapEdge[];
  workItems: WorkItemSummary[];
}
