import { FakeMediaQueryList } from "./test/fakeMediaQueryList";

// jsdom has no canvas; the favicon is drawn in a real browser and checked there.
HTMLCanvasElement.prototype.getContext = () => null;

// jsdom has no matchMedia; by default nothing matches (dark, motion allowed). Tests override it per case.
// oxlint-disable-next-line typescript/no-unnecessary-condition -- jsdom has no matchMedia
window.matchMedia ??= (media: string) => new FakeMediaQueryList(media, false);

// jsdom has no layout, so nothing ever changes size; a ResizeObserver that never calls back is enough.
// oxlint-disable-next-line typescript/no-unnecessary-condition -- jsdom has no ResizeObserver
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};
