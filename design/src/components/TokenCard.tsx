import { useId, useState } from 'react';
import type { ChangeEvent, FormEvent } from 'react';
import { Logo, Wordmark } from './Brand';

export const TOKEN_STATES = ['empty', 'wrong', 'locked', 'offline'] as const;
export type TokenState = (typeof TOKEN_STATES)[number];

export interface TokenCardProps {
  state?: TokenState;
  value?: string;
  onValueChange?: (value: string) => void;
  onSubmit?: (value: string) => void;
}

const MESSAGES: Partial<Record<TokenState, string>> = {
  wrong: 'That token is not valid.',
  locked: 'Too many attempts. Try again in 12 minutes.',
  offline: 'The server could not be reached. Try again.',
};

/** The approved token page's card (direction 8.9), carried over unchanged. */
export function TokenCard({ state = 'empty', value, onValueChange, onSubmit }: TokenCardProps) {
  const [own, setOwn] = useState('');
  const token = value ?? own;
  const errorId = useId();
  const message = MESSAGES[state];
  const locked = state === 'locked';
  const invalid = state === 'wrong';

  function change(e: ChangeEvent<HTMLInputElement>) {
    if (value === undefined) setOwn(e.target.value);
    onValueChange?.(e.target.value);
  }

  function submit(e: FormEvent<HTMLFormElement>) {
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
            aria-describedby={message ? errorId : undefined}
          />
          {message && (
            <div className="token-error" id={errorId} data-testid="token-error" role="alert">
              {message}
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
