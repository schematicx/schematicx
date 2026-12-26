import type { ReactNode } from "react";
import type { WorkItemLink } from "../issueTypes";
import { TrackerLinks } from "./TrackerLinks";

/**
 * A list row with the work item's external tickets as its last column. The links sit outside the row's button, since
 * a link inside a button is not valid HTML, so each is its own tab stop after the row. A row without links keeps the
 * empty column, so it ends at the same x as a row with one.
 */
export function RowLinks({ links, children }: { links: WorkItemLink[]; children: ReactNode }) {
  return (
    <div className="row-item">
      {children}
      {links.length === 0 ? <span className="row-links" aria-hidden="true" /> : <TrackerLinks links={links} className="row-links" />}
    </div>
  );
}
