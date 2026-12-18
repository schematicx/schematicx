/** The page for a work item address that names no work item. */
export function WorkItemNotFound() {
  return (
    <div className="wk-page" data-testid="page-work-item">
      <div className="empty wk-not-found" data-testid="work-item-not-found">
        <span className="empty-title">No work item at this address</span>
        <span className="empty-text">Check the link, or find the work in the Work items list.</span>
        <a className="empty-action" href="#work-items" data-testid="work-item-back">Back to Work items</a>
      </div>
    </div>
  );
}
