import { Fragment } from "react";
import type { Crumb } from "../lib/breadcrumb";
import { cleanText } from "../lib/text";

interface Props {
  crumbs: Crumb[];
  /** A link at the bar's right end, outside the path: another agent of the same station. */
  aside?: Crumb | null;
}

export function Breadcrumb({ crumbs, aside = null }: Props) {
  return (
    <nav className="top-bar crumb-bar" data-testid="breadcrumb" aria-label="Breadcrumb">
      {crumbs.map((crumb, index) => {
        const last = index === crumbs.length - 1;
        const label = cleanText(crumb.label);
        const testId = crumb.testId ?? `crumb-${index}`;
        return (
          <Fragment key={`${index}-${crumb.label}`}>
            {index > 0 && (
              <span className="crumb-sep" aria-hidden="true">
                ›
              </span>
            )}
            {last || crumb.open === null ? (
              <span className={`crumb${last ? " cur" : ""}`} data-testid={testId} aria-current={last ? "page" : undefined}>
                {label}
              </span>
            ) : (
              <button type="button" className="crumb" data-testid={testId} onClick={crumb.open}>
                {label}
              </button>
            )}
          </Fragment>
        );
      })}
      {aside?.open && (
        <>
          <span className="spacer" />
          <button type="button" className="crumb crumb-aside" data-testid={aside.testId} onClick={aside.open}>
            {`${cleanText(aside.label)} ›`}
          </button>
        </>
      )}
    </nav>
  );
}
