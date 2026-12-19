/** The Overview without a map: no factory yet, or none with the key asked for, with a link to the first one when `back`. */
export function NoFactory({ title, text, back = false }: { title: string; text: string; back?: boolean }) {
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Overview</h1>
      </div>
      <div className="empty ov-missing" data-testid="factory-not-found">
        <span className="empty-title">{title}</span>
        <span className="empty-text">{text}</span>
        {back && <a className="empty-action" href="#overview" data-testid="factory-back">Open the first factory</a>}
      </div>
    </div>
  );
}
