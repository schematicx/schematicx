import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { ISSUES_START, issuesHash, type IssueFloor, type IssueStatus, type IssuesRoute } from "../lib/issues";
import type { FactoryWorkItem, StationInfo, WorkItem, WorkItemStatus } from "../issueTypes";
import { IssuesPage } from "./IssuesPage";

export const ticket = (number: number, status: WorkItemStatus, patch: Partial<WorkItem> = {}): WorkItem => ({
  id: `t${number}`, number, ref: `C-${number}`, links: [], title: `WorkItem ${number}`, repo: "o/r", route: [], currentStation: "build", currentTitle: "Build", status, since: number, agents: [], pullRequests: [], subIssues: [], stations: {}, ...patch,
});

const STATIONS: StationInfo[] = [
  { name: "spec", title: "Spec", agent: true },
  { name: "build", title: "Build", agent: true },
  { name: "merge", title: "Merge", agent: true },
];

type Open = (floor: string, id: string) => void;

interface HarnessProps {
  workItems: FactoryWorkItem[];
  floors: IssueFloor[];
  pill: IssueStatus;
  onPill: (p: IssueStatus) => void;
  onOpen: Open;
  initial: string;
  initialStation: string | null;
  start?: Partial<IssuesRoute>;
  onHash?: (hash: string) => void;
}

function Harness({ workItems, floors, pill, onPill, onOpen, initial, initialStation, start = {}, onHash = () => {} }: HarnessProps) {
  const [route, setRoute] = useState<IssuesRoute>({ ...ISSUES_START, pill, q: initial, station: initialStation, ...start });
  return (
    <IssuesPage
      workItems={workItems}
      floors={floors}
      route={route}
      onRoute={(next) => {
        if (next.pill !== route.pill) onPill(next.pill);
        onHash(issuesHash(next));
        setRoute(next);
      }}
      onOpen={onOpen}
    />
  );
}

export const showFloors = (tickets: FactoryWorkItem[], floors: IssueFloor[], pill: IssueStatus, onOpen: Open = () => {}, initialStation: string | null = null) =>
  render(<Harness workItems={tickets} floors={floors} pill={pill} onPill={() => {}} onOpen={onOpen} initial="" initialStation={initialStation} />);

export const showRoute = (tickets: FactoryWorkItem[], floors: IssueFloor[], start: Partial<IssuesRoute>, onHash: (hash: string) => void = () => {}) =>
  render(<Harness workItems={tickets} floors={floors} pill={start.pill ?? "need"} onPill={() => {}} onOpen={() => {}} initial="" initialStation={null} start={start} onHash={onHash} />);

// One floor, core, as most tests need.
export const show = (tickets: WorkItem[], pill: IssueStatus = "need", onOpen: Open = () => {}, onPill: (p: IssueStatus) => void = () => {}, initial = "", initialStation: string | null = null) =>
  render(
    <Harness
      workItems={tickets.map((t) => ({ factory: "core", workItem: t }))}
      floors={[{ key: "core", name: "core", stations: STATIONS }]}
      pill={pill}
      onPill={onPill}
      onOpen={onOpen}
      initial={initial}
      initialStation={initialStation}
    />,
  );

export const type = (text: string) => fireEvent.change(screen.getByTestId("issues-search"), { target: { value: text } });

export const rowIds = () => Array.from(document.querySelectorAll('[data-testid^="issue-row-"]')).map((el) => el.getAttribute("data-testid")!);
export const buttonName = (id: string) => screen.getByTestId(id).getAttribute("aria-label");
export const sub = (id: string) => screen.getByTestId(`issue-row-core-${id}`).querySelector(".is-sub")!.textContent;

export const MIXED = [
  ticket(1, "needs-input"),
  ticket(2, "failed", { failReason: "Check failed." }),
  ticket(3, "running"),
  ticket(4, "idle"),
  ticket(5, "held"),
  ticket(6, "done"),
];
