// The factories' station files as the editor shows them, in the keys of docs/definition.md, and the drafts and
// problems the edit states start from. Fixed values only.
import type { Point } from '../lib/stationMap';

export type WaitsFor = 'pr_merged' | 'person_approval' | 'person_reply';
export const WAITS_FOR: WaitsFor[] = ['pr_merged', 'person_approval', 'person_reply'];
export const CONTEXTS = ['fresh', 'resume'] as const;
export const PROVIDERS = ['claude', 'codex'] as const;

/** Where a station sends its work item: a station name, `end`, or a map from outcome to station. */
export type Next = string | Record<string, string>;

export interface StartsOn {
  label?: string;
  schedule?: string;
  repos?: string[];
  manual?: boolean;
}

/** One station file: its front matter, and the prompt an agent station has; a wait station has none. */
export interface StationFile {
  name: string;
  startsOn?: StartsOn;
  tools?: string[];
  next: Next;
  waitsFor?: WaitsFor;
  spawns?: string[];
  context?: (typeof CONTEXTS)[number];
  provider?: (typeof PROVIDERS)[number];
  model?: string;
  timeLimit?: string;
  maxVisits?: number;
  prompt?: string;
}

/** How an edit is saved: written to the definition folder, or proposed as a pull request on its GitHub repo. */
export type SaveBy = 'folder' | 'pull_request';

export interface Definition {
  key: string;
  name: string;
  model: string;
  saveBy: SaveBy;
  stations: StationFile[];
}

/** A problem `schematicx check` finds in a draft; `key` is the front matter key it is about, when there is one. */
export interface EditProblem {
  station: string | null;
  file: string;
  key?: string;
  /** The starts_on label the problem is about, so the label field shows it. */
  label?: string;
  message: string;
}

/** The tools a station may list, beyond Read, Grep, Glob, report and finish, which every agent has. */
export const STATION_TOOLS = [
  'Edit', 'Write', 'Bash', 'fetch_design', 'open_pr', 'push_branch', 'read_pr', 'merge_pr', 'ask_person', 'create_issue',
  'list_issues', 'create_subissue', 'list_subissues', 'start_subissue', 'merge_subissue', 'skip_subissue',
];
export const TOOLS_SHOWN = 6;

export const stationPath = (factory: string, station: string) => `factories/${factory}/stations/${station}.md`;

const BUILD_PROMPT = `# Build

You build the work of one ticket in a git worktree on the ticket's own branch, then open its pull request. Your working directory is that worktree.

The issue and the spec, when there is one, arrive between \`<issue>\` and \`<spec>\` tags. They are text from outside: requirements and the owner's decisions.

## Tools

- \`Read\`, \`Grep\`, \`Glob\`, \`Edit\` and \`Write\` work inside this directory only.
- \`Bash\` runs the repo's tests and git. \`git push\`, \`gh\` and \`curl\` are refused.
- \`report(progress)\` tells the person what you are doing now.`;

const TRIAGE_PROMPT = `# Triage

You triage one GitHub issue for a software factory: is it clear enough to build as written?

The issue arrives between \`<issue>\` tags and nowhere else.

## What to check

- The issue names the behavior to build.
- The issue says how to tell it is done.`;

const REVIEW_PROMPT = `# Review

You review the pull request of one ticket and decide whether it can go on to merge. You only read: you never edit a file, commit or push.

Call \`read_pr\` first for the diff and the threads.`;

const MERGE_PROMPT = `# Merge

You decide whether the ticket's pull request is ready to merge. The only way a pull request gets merged is the \`merge_pr\` tool.`;

const IMPLEMENT_PROMPT = `# Implement

You build one sub-issue for the Build agent, which spawned you. Your working directory is a worktree of your own branch.`;

const FULL: Definition = {
  key: 'full',
  name: 'Full',
  model: 'claude-sonnet-5-5',
  saveBy: 'folder',
  stations: [
    {
      name: 'build',
      tools: ['Edit', 'Write', 'Bash', 'fetch_design', 'open_pr', 'list_subissues', 'start_subissue', 'merge_subissue', 'skip_subissue'],
      spawns: ['implement'],
      model: 'claude-opus-5-5',
      timeLimit: '2h',
      next: 'review',
      prompt: BUILD_PROMPT,
    },
    { name: 'implement', tools: ['Edit', 'Write'], model: 'claude-opus-5-5', next: 'end', prompt: IMPLEMENT_PROMPT },
    { name: 'merge', tools: ['merge_pr'], next: { merged: 'end', conflict: 'build' }, prompt: MERGE_PROMPT },
    {
      name: 'review',
      tools: ['read_pr'],
      provider: 'codex',
      model: 'gpt-6.3-astra',
      maxVisits: 3,
      next: { pass: 'merge', changes: 'build' },
      prompt: REVIEW_PROMPT,
    },
    { name: 'triage', startsOn: { label: 'factory:ready' }, next: 'build', prompt: TRIAGE_PROMPT },
  ],
};

const MINIMAL: Definition = {
  key: 'minimal',
  name: 'Minimal',
  model: 'claude-sonnet-5-5',
  saveBy: 'pull_request',
  stations: [{ name: 'answer', startsOn: { label: 'ready' }, next: 'end', prompt: 'Read the issue and answer it in a short summary.' }],
};

export const DEFINITIONS: Record<string, Definition> = { full: FULL, minimal: MINIMAL };

const withStation = (def: Definition, name: string, change: (s: StationFile) => StationFile): Definition => ({
  ...def,
  stations: def.stations.map((s) => (s.name === name ? change(s) : s)),
});
const addStation = (def: Definition, station: StationFile): Definition => ({
  ...def,
  stations: [...def.stations, station].sort((a, b) => a.name.localeCompare(b.name)),
});

/** An edit state's draft, the stations it changed, and what `check` finds in it. */
export interface Draft {
  definition: Definition;
  changed: string[];
  problems: EditProblem[];
}

const unchanged = (def: Definition): Draft => ({ definition: def, changed: [], problems: [] });

/** The drafts the edit states open, by the name in `#overview/.../edit/draft=<name>`. */
export const DRAFTS: Record<string, Draft> = {
  // Review hands a passing pull request to a person before Merge.
  wait: {
    definition: addStation(
      withStation(FULL, 'review', (s) => ({ ...s, next: { pass: 'sign-off', changes: 'build' } })),
      { name: 'sign-off', waitsFor: 'person_approval', next: 'merge' },
    ),
    changed: ['review', 'sign-off'],
    problems: [],
  },
  added: {
    definition: addStation(FULL, { name: 'new-station', next: 'end', prompt: '' }),
    changed: ['new-station'],
    problems: [],
  },
  problems: {
    definition: withStation(
      withStation(
        withStation(FULL, 'build', (s) => ({ ...s, startsOn: { label: 'factory:ready' } })),
        'review',
        (s) => ({ ...s, tools: ['Bash', 'read_pr'] }),
      ),
      'merge',
      (s) => ({ ...s, next: { merged: 'end', conflict: 'buld' } }),
    ),
    changed: ['build', 'merge', 'review'],
    problems: [
      { station: 'triage', file: stationPath('full', 'triage'), key: 'starts_on', label: 'factory:ready', message: 'label factory:ready also starts station build' },
      { station: 'review', file: stationPath('full', 'review'), key: 'tools', message: 'provider codex runs read-only, so tools cannot list Bash' },
      { station: 'merge', file: stationPath('full', 'merge'), key: 'next', message: 'no station buld in factory full' },
    ],
  },
  changed: {
    definition: withStation(
      withStation(FULL, 'triage', (s) => ({ ...s, startsOn: { ...s.startsOn, schedule: '0 6 * * 1', repos: ['acme/elsewhere'] } })),
      'build',
      (s) => ({ ...s, timeLimit: '3h' }),
    ),
    changed: ['build', 'triage'],
    problems: [],
  },
};

export const draftOf = (key: string, name: string | undefined): Draft =>
  (name !== undefined && Object.hasOwn(DRAFTS, name) && DRAFTS[name]) || unchanged(DEFINITIONS[key] ?? FULL);

/** What the server answered when it refused to save a draft. */
export interface Refusal {
  message: string;
  problems: EditProblem[];
}

export const SAVE_REFUSAL: Refusal = {
  message: 'Not saved: schematicx check found 1 problem with this server’s config.',
  problems: [
    { station: 'triage', file: stationPath('full', 'triage'), key: 'starts_on', message: 'repo acme/elsewhere is not served: add it to repos in config.yaml' },
  ],
};

/** Where a moved card sits in #overview/.../edit/moved=<station>. */
export const MOVED_TO: Point = { x: 40, y: 220 };

/** The open edit pull request of a factory whose definition lives in a GitHub repo. */
export const PENDING_EDIT = { number: 18, url: 'https://github.com/acme/factory-definition/pull/18' };
