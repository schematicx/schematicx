import type { ReactNode } from "react";
import type { WorkItemLink } from "../issueTypes";
import { TrackerLinks } from "./TrackerLinks";

/**
 * A list row with the work item's external tickets beside it. The links sit outside the row's button, since a link
 * inside a button is not valid HTML, so each is its own tab stop after the row; a row without links is drawn as it is.
 */
export function RowLinks({ links, children }: { links: WorkItemLink[]; children: ReactNode }) {
  if (links.length === 0) return <>{children}</>;
  return (
    <div className="row-item">
      {children}
      <TrackerLinks links={links} className="row-links" />
    </div>
  );
}
