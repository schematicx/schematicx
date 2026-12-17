// Titles come from GitHub; control and bidi-override characters could hide what the owner reads. ZWJ stays for emoji.
const UNSAFE = /(?!‍)[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu;

export function cleanText(text: string): string {
  return text.replace(UNSAFE, ' ').replace(/ {2,}/g, ' ').trim();
}

/** Time of day as "14:05". */
export function clockTime(at: number): string {
  return at > 0 ? new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false }) : '';
}
