import { useEffect, useRef, useState } from "react";
import type { Factory } from "../types";
import { removeStored } from "./storage";

export interface Factories {
  /** Every served factory, sorted by name, which is the floor order (floor 1 first); empty until the list has loaded. */
  factories: Factory[];
}

const byName = (a: Factory, b: Factory) => a.name.localeCompare(b.name) || a.key.localeCompare(b.key);

const HUES = [230, 160, 30, 300, 80, 200, 340, 120];

// Letters NFD does not split into a base letter and a mark; the engine's factoryKey uses the same table.
const LETTER_SPELLINGS: Readonly<Record<string, string>> = {
  ø: "o",
  æ: "ae",
  œ: "oe",
  ß: "ss",
  ł: "l",
  đ: "d",
  ð: "d",
  þ: "th",
};

const convertLetters = (text: string) =>
  text
    .toLowerCase()
    .normalize("NFD")
    .replace(/\p{M}/gu, "")
    .replace(/[øæœßłđðþ]/g, (letter) => LETTER_SPELLINGS[letter] ?? letter);

/**
 * The key the engine derives from a name: lowercased, accents removed (NFD without combining marks), ø æ œ ß ł đ ð þ
 * spelled in ASCII, runs outside a-z0-9 one hyphen, trimmed of hyphens.
 */
export const factoryKey = (name: string) =>
  convertLetters(name)
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");

/** The distinct letters and digits of a name, as typed and in order, that `factoryKey` would turn into hyphens. */
export function unconvertibleCharacters(name: string): string[] {
  const found: string[] = [];
  for (const character of name) {
    if (found.includes(character)) continue;
    if (/[\p{L}\p{N}]/u.test(convertLetters(character).replace(/[a-z0-9]/g, ""))) found.push(character);
  }
  return found;
}

/** The icon letter and colour the engine derives for a new factory's name (`NewFactoryPullRequests.kt`). */
export function pendingIcon(name: string): { letter: string; color: string } {
  const key = factoryKey(name);
  const parts = key.split("-").filter((part) => part !== "");
  const letter = (parts.length >= 2 ? parts[0]!.charAt(0) + parts[1]!.charAt(0) : key.charAt(0)).toUpperCase();
  let sum = 0;
  for (let i = 0; i < key.length; i++) sum += key.charCodeAt(i) * (i + 1);
  return { letter, color: `oklch(0.68 0.12 ${HUES[sum % HUES.length]})` };
}

// Loads the factory list once. Nothing about the factories is remembered between visits.
export function useFactories(fetcher: typeof fetch = fetch): Factories {
  const [list, setList] = useState<Factory[] | null>(null);
  const probe = useRef(fetcher);

  // Pins and the selected factory were dropped; browsers that stored them should not keep the values.
  useEffect(() => {
    removeStored("factoryPins");
    removeStored("factorySelected");
  }, []);

  useEffect(() => {
    let stopped = false;
    const request = probe.current;
    request("/api/factories")
      .then(async (response) => {
        if (!response.ok) return;
        const body: unknown = await response.json();
        if (stopped || !Array.isArray(body)) return;
        setList([...(body as Factory[])].sort(byName));
      })
      .catch(() => undefined);
    return () => {
      stopped = true;
    };
  }, []);

  return { factories: list ?? [] };
}
