import type { Ref } from "react";

interface Props {
  collapsed: boolean;
  onClick: () => void;
  ref?: Ref<HTMLButtonElement>;
}

// One button for both directions; `collapsed` picks the label and the in-header styling.
export function SidebarToggle({ collapsed, onClick, ref }: Props) {
  const label = collapsed ? "Expand sidebar" : "Collapse sidebar";
  return (
    <button ref={ref} type="button" className={`sidebar-toggle${collapsed ? " in-header" : ""}`} aria-label={label} title={label} onClick={onClick}>
      <span className="sidebar-toggle-icon" aria-hidden="true" />
    </button>
  );
}
