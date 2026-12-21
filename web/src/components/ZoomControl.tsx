interface Props {
  zoom: number;
  onMinus: () => void;
  onPlus: () => void;
  /** Called by a click on the zoom figure. */
  onReset: () => void;
  onFit: () => void;
  className?: string | undefined;
}

export function ZoomControl({ zoom, onMinus, onPlus, onReset, onFit, className }: Props) {
  return (
    <div className={className ? `zoom ${className}` : "zoom"} data-testid="zoom">
      <button type="button" data-testid="zoom-minus" aria-label="Zoom out" onClick={onMinus}>
        −
      </button>
      <button type="button" className="txt" data-testid="zoom-value" onClick={onReset}>
        {`${zoom}%`}
      </button>
      <button type="button" data-testid="zoom-plus" aria-label="Zoom in" onClick={onPlus}>
        +
      </button>
      <button type="button" className="txt" data-testid="zoom-fit" onClick={onFit}>
        Fit
      </button>
    </div>
  );
}
