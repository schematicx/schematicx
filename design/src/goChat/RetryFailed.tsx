/** Says a Retry did not reach the server; the Retry button stays, so the reader can press it again. */
export function RetryFailed() {
  return (
    <div className="retry-failed" role="alert" data-testid="work-item-retry-failed">
      <span className="mark-fail" aria-hidden="true" />
      Retry didn’t reach the server. Press Retry to try again.
    </div>
  );
}
