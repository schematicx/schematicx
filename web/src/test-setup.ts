import { FakeMediaQueryList } from "./test/fakeMediaQueryList";

// jsdom has no canvas; the favicon is drawn in a real browser and checked there.
HTMLCanvasElement.prototype.getContext = () => null;

// jsdom has no matchMedia; by default nothing matches (dark, motion allowed). Tests override it per case.
// oxlint-disable-next-line typescript/no-unnecessary-condition -- the DOM types say matchMedia is always there; jsdom lacks it
window.matchMedia ??= (media: string) => new FakeMediaQueryList(media, false);
