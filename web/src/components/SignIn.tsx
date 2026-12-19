import type { ReactNode } from "react";

/** The sign-in screen: there are no passwords, so the only way in is the link the server printed. */
export function NoPassword({ notice }: { notice?: string }) {
  return (
    <Card>
      <h1 className="gate-title">Factory</h1>
      {notice && <p className="gate-note">{notice}</p>}
      <p className="gate-note">No password is set yet. Open the sign-in link the server printed when it started.</p>
    </Card>
  );
}

function Card({ children }: { children: ReactNode }) {
  return (
    <div className="app">
      <div className="gate">
        <div className="gate-card">{children}</div>
      </div>
    </div>
  );
}
