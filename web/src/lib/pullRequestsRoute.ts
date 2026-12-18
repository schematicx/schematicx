/** A choice of the Status picker: every unmerged PR, only those waiting for the person, merged ones, or every PR. */
export type PullRequestStatus = "open" | "need" | "merged" | "all";

export const PULL_REQUEST_STATUSES: { key: PullRequestStatus; label: string }[] = [
  { key: "open", label: "Open" },
  { key: "need", label: "Needs you" },
  { key: "merged", label: "Merged" },
  { key: "all", label: "All" },
];

/** An order of the list by the work item's start: newest or oldest first. */
export type PullRequestSort = "newest" | "oldest";

export const PULL_REQUEST_SORTS: { key: PullRequestSort; label: string }[] = [
  { key: "newest", label: "Newest" },
  { key: "oldest", label: "Oldest" },
];

/** The filters of the Pull requests page as the address hash holds them. */
export interface PullRequestsRoute {
  status: PullRequestStatus;
  /** A factory key; null, or a key no factory has, lists every factory. */
  factory: string | null;
  sort: PullRequestSort;
  q: string;
  statusMenu: boolean;
  factoryMenu: boolean;
  sortMenu: boolean;
}

/** The plain `#prs` page: Open in every factory, Newest, no search, every menu closed. */
export const PULL_REQUESTS_START: PullRequestsRoute = {
  status: "open",
  factory: null,
  sort: "newest",
  q: "",
  statusMenu: false,
  factoryMenu: false,
  sortMenu: false,
};

function decoded(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/** The route of a `#prs` hash; null for a hash of another page. An unknown `state=` or `sort=` reads as the default. */
export function pullRequestsRouteFromHash(hash: string): PullRequestsRoute | null {
  const segments = hash.split(/[/?]/);
  if (segments[0] !== "#prs") return null;
  const value = (name: string) => segments.find((part) => part.startsWith(`${name}=`))?.slice(name.length + 1);
  const state = value("state");
  const sort = value("sort");
  const factory = value("factory");
  return {
    status: PULL_REQUEST_STATUSES.find((s) => s.key === state)?.key ?? "open",
    factory: factory ? decoded(factory) : null,
    sort: PULL_REQUEST_SORTS.find((s) => s.key === sort)?.key ?? "newest",
    q: decoded(value("q") ?? ""),
    statusMenu: segments.includes("status-menu"),
    factoryMenu: segments.includes("factory-menu"),
    sortMenu: segments.includes("sort-menu"),
  };
}

/** The hash of a route; Open, every factory, Newest and an empty search are left out, so the clean page is `#prs`. */
export function pullRequestsHash(route: PullRequestsRoute): string {
  const segments = ["#prs"];
  if (route.status !== "open") segments.push(`state=${route.status}`);
  if (route.factory !== null) segments.push(`factory=${encodeURIComponent(route.factory)}`);
  if (route.q !== "") segments.push(`q=${encodeURIComponent(route.q)}`);
  if (route.sort !== "newest") segments.push(`sort=${route.sort}`);
  if (route.statusMenu) segments.push("status-menu");
  if (route.factoryMenu) segments.push("factory-menu");
  if (route.sortMenu) segments.push("sort-menu");
  return segments.join("/");
}
