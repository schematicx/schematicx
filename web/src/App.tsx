import type { Api } from "./api";
import { Gate } from "./Gate";
import { Shell } from "./components/Shell";
import "./styles/theme.css";
import "./styles/app.css";
import "./styles/token.css";

export function App({ api }: { api: Api }) {
  return (
    <Gate api={api}>
      <Shell>{null}</Shell>
    </Gate>
  );
}
