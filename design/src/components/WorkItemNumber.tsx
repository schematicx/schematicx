/** A work item's floor ref (`C-37`), which every work item has, and the space before its title. */
export function WorkItemNumber({ workItemRef, className }: { workItemRef: string; className: string }) {
  return (
    <>
      <span className={className}>{workItemRef}</span>{" "}
    </>
  );
}
