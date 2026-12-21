// jsdom has no MediaQueryList; this one's `matches` a test sets, and `flip` sends `change` as a resized browser does.
export class FakeMediaQueryList extends EventTarget implements MediaQueryList {
  matches: boolean;
  readonly media: string;
  onchange: MediaQueryList["onchange"] = null;

  constructor(media: string, matches: boolean) {
    super();
    this.media = media;
    this.matches = matches;
  }

  flip(matches: boolean): void {
    this.matches = matches;
    this.dispatchEvent(new Event("change"));
  }

  // The deprecated listener API; the client uses addEventListener, so a call here is a mistake.
  addListener(): void {
    throw new Error("MediaQueryList.addListener is deprecated; use addEventListener");
  }

  removeListener(): void {
    throw new Error("MediaQueryList.removeListener is deprecated; use removeEventListener");
  }
}
