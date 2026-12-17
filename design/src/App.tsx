import { useRoute } from './router';
import { FACTORIES, FACTORY_MAPS, GITHUB_ERROR, REPOSITORIES, TRIGGER_LABEL, WORK_ITEMS, WORK_ITEM_DETAILS } from './data/sample';
import { TokenCard, TOKEN_STATES, type TokenState } from './components/TokenCard';
import { Shell } from './components/Shell';
import { WorkItemsPage } from './components/WorkItemsPage';
import { WorkItemPage } from './components/WorkItemPage';
import { AgentChat } from './components/AgentChat';
import { MetricsPage } from './components/MetricsPage';
import { OverviewPage } from './components/OverviewPage';
import { METRICS_NOW, USAGE_FACTORIES, sampleUsage } from './data/usage';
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
          factories={USAGE_FACTORIES}
          route={metrics}
          onRoute={(next) => { window.location.hash = metricsHash(next); }}
          now={METRICS_NOW}
        />
      </Shell>
    );
  }

  if (route.page === 'overview') {
    const key = route.params.factory ?? FACTORIES[0].key;
    const factory = Object.hasOwn(FACTORY_MAPS, key) ? FACTORY_MAPS[key] : FACTORY_MAPS[FACTORIES[0].key];
    const zoom = /^\d+$/.test(route.params.zoom ?? '') ? Number(route.params.zoom) : 100;
    return (
      <Shell>
        <OverviewPage key={`${factory.key}/${zoom}`} factory={factory} factories={FACTORIES} zoom={zoom} station={route.params.station} />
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
    const back = route.params.back === 'overview' ? FACTORIES.find((f) => f.key === route.params.factory) : undefined;
    return <Shell><WorkItemPage item={agent ? null : item} back={back} /></Shell>;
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
