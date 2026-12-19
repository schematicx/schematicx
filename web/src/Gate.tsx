import { useState } from "react";
import type { ReactNode } from "react";
import type { Api } from "./api";
import { TokenCard } from "./components/TokenCard";
import { useSession } from "./lib/session";

/** Shows the token page until the server has a session, then its children, which are handed the way to sign out. */
export function Gate({ api, children }: { api: Api; children: (signOut: () => void) => ReactNode }) {
  const { session, signIn, signOut } = useSession(api);
  const [token, setToken] = useState("");

  if (session.status === "loading") return null;
  if (session.status === "signed-in") return children(signOut);

  async function submit(value: string) {
    const state = await signIn(value);
    // Only a wrong token stays in the field, so the user can see what was refused and fix it.
    if (state === "locked" || state === "offline") setToken("");
  }

  return (
    <main className="token-page">
      <TokenCard
        state={session.token}
        lockedMinutes={session.lockedMinutes}
        value={token}
        onValueChange={setToken}
        onSubmit={(value) => void submit(value)}
      />
    </main>
  );
}
