import { useRoute } from './router';
import { GITHUB_ERROR, REPOSITORIES, TRIGGER_LABEL, WORK_ITEMS, WORK_ITEM_DETAILS } from './data/sample';
import { TokenCard, TOKEN_STATES, type TokenState } from './components/TokenCard';
import { Shell } from './components/Shell';
import { WorkItemsPage } from './components/WorkItemsPage';
import { WorkItemPage } from './components/WorkItemPage';
import { AgentChat } from './components/AgentChat';
import { MetricsPage } from './components/MetricsPage';
import { FACTORIES, METRICS_NOW, sampleUsage } from './data/usage';
import { metricsHash, metricsRouteFromHash } from './lib/usage';

/** Fixed value shown in the token field on #token/state=wrong. */
const SAMPLE_PASTED_TOKEN = 'sxk_8f3a1c9e7b2d4f60a5e1c3b7';
/** How far #.../scroll=mid scrolls the long output, in px. */
const SCROLL_MID = 520;
const METRICS_PRS = sampleUsage(METRICS_NOW, REPOSITORIES[0]!);

export default function App() {
  const route = useRoute();

  if (route.page === 'token') {
    const s = route.params.state as TokenState | undefined;
    const state: TokenState = s && TOKEN_STATES.includes(s) ? s : 'empty';
    return (
      <main className="token-page">
        <TokenCard key={state} state={state} value={state === 'wrong' ? SAMPLE_PASTED_TOKEN : undefined} />
      </main>
    );
  }

  if (route.page === 'metrics') {
    const metrics = metricsRouteFromHash(window.location.hash) ?? metricsRouteFromHash('#metrics')!;
    return (
      <Shell page="metrics">
        <MetricsPage
          prs={METRICS_PRS}
          factories={FACTORIES}
          route={metrics}
          onRoute={(next) => { window.location.hash = metricsHash(next); }}
          now={METRICS_NOW}
        />
      </Shell>
    );
  }

  if (route.page === 'work-item') {
    const item = (route.id && Object.hasOwn(WORK_ITEM_DETAILS, route.id) && WORK_ITEM_DETAILS[route.id]) || null;
    const agent = route.params.agent;
    if (item && agent && agent === item.station.toLowerCase()) {
      return (
        <Shell>
          <AgentChat
            item={item}
            offline={route.flags.has('offline')}
            scrollTo={route.params.scroll === 'mid' ? SCROLL_MID : undefined}
          />
        </Shell>
      );
    }
    return <Shell><WorkItemPage item={agent ? null : item} /></Shell>;
  }

  // #work-items and anything unknown
  const query = route.params.q ?? '';
  return (
    <Shell>
      <WorkItemsPage
        items={WORK_ITEMS}
        empty={route.flags.has('empty')}
        query={query}
        onQueryChange={(q) => { window.location.hash = q ? `#work-items/q=${encodeURIComponent(q)}` : '#work-items'; }}
        githubError={route.flags.has('github-error') ? GITHUB_ERROR : null}
        repositories={REPOSITORIES}
        triggerLabel={TRIGGER_LABEL}
      />
    </Shell>
  );
}
