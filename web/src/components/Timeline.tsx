import { useState } from 'react';
import type { WorkItemDetail } from '../data/types';
import { timelineOf } from '../lib/timeline';
import { CheckIcon, Chevron } from './Icons';

/** A work item's Timeline: a row per station visit linking to that agent's chat, oldest first, and Done at the end. */
export function Timeline({ item, origin = '' }: { item: WorkItemDetail; origin?: string }) {
  const [unfolded, setUnfolded] = useState(false);
  const { rows, visits, folded } = timelineOf(item, { unfolded, origin });
  return (
    <section aria-label="Timeline" data-testid="work-item-timeline">
      <div className="wk-section-head"><Chevron /><span className="wk-section-title">Timeline</span><span className="wk-section-count">{visits}</span></div>
      {folded > 0 && (
        <button type="button" className="wk-tl wk-tl-more" data-testid="tl-more" onClick={() => setUnfolded(true)}>
          <span className="wk-tl-when" />
          <span className="wk-tl-icon" aria-hidden="true" />
          <span className="wk-tl-name">{folded} more {folded === 1 ? 'visit' : 'visits'}</span>
        </button>
      )}
      {rows.map((row) =>
        row.kind === 'done' ? (
          <div key={row.key} className="wk-tl wk-tl-done" data-testid="tl-done">
            <span className="wk-tl-when">{row.when}</span>
            <span className="wk-tl-icon" aria-hidden="true"><CheckIcon /></span>
            <span className="wk-tl-name">Done</span>
            <span className="wk-tl-dur" />
          </div>
        ) : (
          <a key={row.key} className={`wk-tl wk-tl-${row.status}${row.spawn ? ' tl-row spawn' : ''}`} href={row.href} data-testid="tl-agent">
            <span className="wk-tl-when">{row.when}</span>
            <span className="wk-tl-icon" aria-hidden="true">{row.status === 'done' ? <CheckIcon /> : <span className="wk-tl-mark" />}</span>
            <span className="wk-tl-name">{row.name}</span>
            {row.parent && <span className="wk-tl-parent">{row.parent}</span>}
            {row.status === 'queued' ? <span className="wk-tl-dur wk-tl-tag">queued</span> : <span className="wk-tl-dur">{row.duration}</span>}
          </a>
        ),
      )}
    </section>
  );
}
