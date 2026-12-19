import { storedFlag } from "./storage";

export type LinkSectionKey = "issues" | "pulls";

const FLAGS: Record<LinkSectionKey, ReturnType<typeof storedFlag>> = {
  issues: storedFlag("factoryIssuesCollapsed"),
  pulls: storedFlag("factoryPullsCollapsed"),
};

export const linkCollapsed = {
  read: (section: LinkSectionKey): boolean => FLAGS[section].read(),
  write: (section: LinkSectionKey, value: boolean): void => FLAGS[section].write(value),
};
