// The one presence mark: a small dot with a label. The label crossfades when its text changes.
export function Presence({ label, mode, pulse = 0, className = "" }: { label: string; mode: "breathe" | "ring"; pulse?: number; className?: string }) {
  return (
    <span className={`presence ${className}`}>
      <span className={`pdot ${mode === "breathe" ? "soft" : mode}`} key={pulse} />
      <span className="plabel" key={label}>
        {label}
      </span>
    </span>
  );
}
