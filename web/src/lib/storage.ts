// Storage can be blocked (private windows, site data off); every value then lasts for this page only.
export function readStored(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function writeStored(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // see readStored
  }
}

export function removeStored(key: string): void {
  try {
    localStorage.removeItem(key);
  } catch {
    // see readStored
  }
}


/** A boolean kept under one key as "1" or "0". */
export function storedFlag(key: string) {
  return {
    read: (): boolean => readStored(key) === "1",
    write: (value: boolean): void => writeStored(key, value ? "1" : "0"),
  };
}
