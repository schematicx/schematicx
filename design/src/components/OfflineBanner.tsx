/** Shown under the top bar on any page when the live stream drops and the page polls instead. */
export function OfflineBanner() {
  return (
    <div className="ob" role="status" data-testid="offline-banner">
      <span className="ob-ring" aria-hidden="true" />
      Live updates stopped. This page now checks for changes every few seconds.
    </div>
  );
}
