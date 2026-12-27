// Sets what the document says of its visibility, as a browser does when its tab goes to the background or comes back.
function setVisibility(state: DocumentVisibilityState) {
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => state });
  Object.defineProperty(document, "hidden", { configurable: true, get: () => state === "hidden" });
  document.dispatchEvent(new Event("visibilitychange"));
}

export const hidePage = () => setVisibility("hidden");
export const showPage = () => setVisibility("visible");
