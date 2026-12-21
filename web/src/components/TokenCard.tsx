import { useId, useState } from 'react';
import type { ChangeEvent, SubmitEvent } from 'react';
import { Logo, Wordmark } from './Brand';

export const TOKEN_STATES = ['empty', 'wrong', 'locked', 'offline'] as const;
export type TokenState = (typeof TOKEN_STATES)[number];

export interface TokenCardProps {
  state?: TokenState;
  value?: string;
  onValueChange?: (value: string) => void;
  onSubmit?: (value: string) => void;
  /** Minutes until the next attempt is allowed, shown in the locked message. */
  lockedMinutes?: number | undefined;
}

function message(state: TokenState, lockedMinutes: number): string | undefined {
  switch (state) {
    case 'wrong':
      return 'That token is not valid.';
    case 'locked':
      return `Too many attempts. Try again in ${lockedMinutes} ${lockedMinutes === 1 ? 'minute' : 'minutes'}.`;
    case 'offline':
      return 'The server could not be reached. Try again.';
    default:
      return undefined;
  }
}

/** The approved token page's card (direction 8.9), carried over unchanged. */
export function TokenCard({ state = 'empty', value, onValueChange, onSubmit, lockedMinutes = 12 }: TokenCardProps) {
  const [own, setOwn] = useState('');
  const token = value ?? own;
  const errorId = useId();
  const error = message(state, lockedMinutes);
  const locked = state === 'locked';
  const invalid = state === 'wrong';

  function change(e: ChangeEvent<HTMLInputElement>) {
    if (value === undefined) setOwn(e.target.value);
    onValueChange?.(e.target.value);
  }

  function submit(e: SubmitEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!locked) onSubmit?.(token);
  }

  return (
    <div className="token-card" data-testid="token-card">
      <div className="token-brand">
        <Logo />
        <h1 className="token-title">
          <Wordmark />
        </h1>
      </div>

      <form className="token-form" aria-label="Access token" onSubmit={submit} noValidate>
        <div className="token-field">
          <input
            className="token-input"
            data-testid="token-input"
            type="password"
            name="token"
            placeholder="Access token"
            aria-label="Access token"
            autoComplete="off"
            spellCheck={false}
            value={token}
            onChange={change}
            aria-invalid={invalid || undefined}
            aria-describedby={error ? errorId : undefined}
          />
          {error && (
            <div className="token-error" id={errorId} data-testid="token-error" role="alert">
              {error}
            </div>
          )}
        </div>

        <button className="token-continue" data-testid="token-continue" type="submit" disabled={locked}>
          Continue
        </button>

        <p className="token-help" data-testid="token-help">
          Paste the token <code className="token-cmd">schematicx init</code> printed.
          <br />
          Lost&nbsp;it? Run <code className="token-cmd">schematicx token reset</code>.
        </p>
      </form>
    </div>
  );
}
