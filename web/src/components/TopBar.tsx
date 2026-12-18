export function TopBar({ title }: { title: string }) {
  return (
    <div className="top-bar" data-testid="top-bar">
      <span className="top-bar-title">{title}</span>
    </div>
  );
}
