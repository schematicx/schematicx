import { ALLOW_STATES, AllowCard, type AllowState } from "../components/AllowCard";
import type { Route } from "../router";

// The design's sample request, on the fixture world's clock: 2 Nov 2026 14:00 UTC, so 30 days ends on 2 Dec.
const ALLOW_NOW = Date.UTC(2026, 10, 2, 14, 0, 0);

/** The Allow page state `#allow[/state=<name>]` names, or null for any other route and for a live request. */
export function allowFixtureState(route: Route): AllowState | null {
  if (route.page !== "allow" || route.params.request !== undefined) return null;
  const state = route.params.state ?? "none";
  return (ALLOW_STATES as readonly string[]).includes(state) ? (state as AllowState) : null;
}

/** One state of the Allow page as the design draws it, live to clicks but answering nothing. */
export function AllowFixture({ state }: { state: AllowState }) {
  return (
    <main className="token-page allow-page">
      <AllowCard key={state} state={state} app="Claude Code" redirect="http://localhost:53682/callback" defaultName="Claude on my laptop" now={ALLOW_NOW} />
    </main>
  );
}
