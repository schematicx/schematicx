// What the editor derives from a station file: its title, the map's stations and lines, and the file's text.
import type { Definition, Next, StationFile } from '../data/definition';
import type { MapEdge, MapStation } from '../data/types';
import { mapStation, nextLine, spawnLine } from './stationMap';

export const isWait = (s: StationFile) => s.prompt === undefined;

export const titleOf = (name: string) => {
  const words = name.replace(/[-_]/g, ' ');
  return words.charAt(0).toUpperCase() + words.slice(1);
};

/** The exits of `next` in order: one with an empty outcome for a plain `next: <station>`. */
export function exitsOf(next: Next): { outcome: string; target: string }[] {
  return typeof next === 'string' ? [{ outcome: '', target: next }] : Object.entries(next).map(([outcome, target]) => ({ outcome, target }));
}

export function mapOf(def: Definition): { stations: MapStation[]; edges: MapEdge[] } {
  const stations = def.stations.map((s) =>
    mapStation(s.name, titleOf(s.name), isWait(s), { ...(s.waitsFor ? { waitsFor: s.waitsFor } : {}), ...(s.startsOn ? { startsOn: s.startsOn } : {}) }));
  const edges = def.stations.flatMap((s) => [
    ...exitsOf(s.next).map(({ outcome, target }) => nextLine(s.name, target, outcome || undefined)),
    ...(s.spawns ?? []).map((to) => spawnLine(s.name, to)),
  ]);
  return { stations, edges };
}

const flow = (items: string[]) => `[${items.join(', ')}]`;
const scalar = (v: string) => (/^[\w./:-]+$/.test(v) && !/^\d/.test(v) ? v : JSON.stringify(v));

/** The station's file as it is written: front matter in the keys of docs/definition.md, then the prompt. */
export function stationText(s: StationFile): string {
  const lines: string[] = ['---'];
  if (s.startsOn) {
    lines.push('starts_on:');
    if (s.startsOn.label !== undefined) lines.push(`  label: ${scalar(s.startsOn.label)}`);
    if (s.startsOn.schedule !== undefined) lines.push(`  schedule: ${JSON.stringify(s.startsOn.schedule)}`);
    if (s.startsOn.repos?.length) lines.push(`  repos: ${flow(s.startsOn.repos)}`);
    if (s.startsOn.manual) lines.push('  manual: true');
  }
  if (s.tools?.length) lines.push(`tools: ${flow(s.tools)}`);
  lines.push(
    typeof s.next === 'string'
      ? `next: ${s.next}`
      : `next: { ${Object.entries(s.next).map(([o, t]) => `${o}: ${t}`).join(', ')} }`,
  );
  if (s.waitsFor) lines.push(`waits_for: ${s.waitsFor}`);
  if (s.spawns?.length) lines.push(`spawns: ${flow(s.spawns)}`);
  if (s.context) lines.push(`context: ${s.context}`);
  if (s.provider) lines.push(`provider: ${s.provider}`);
  if (s.model) lines.push(`model: ${s.model}`);
  if (s.timeLimit) lines.push(`time_limit: ${s.timeLimit}`);
  if (s.maxVisits !== undefined) lines.push(`max_visits: ${s.maxVisits}`);
  lines.push('---');
  if (s.prompt) lines.push(s.prompt);
  return `${lines.join('\n')}\n`;
}
