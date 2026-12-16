import { createRoot } from "react-dom/client";
import { App } from "../App";

// The demo page (`web/fixtures.html`): the App over fixed sample data, which pixel-diff compares with the design.
// Until the client has screens, it is the empty app.
const root = document.getElementById("root");
if (!root) throw new Error("no #root element");
createRoot(root).render(<App />);
