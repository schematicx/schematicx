export interface DiffBlocks {
  green: number;
  red: number;
  empty: number;
}

const BLOCKS = 5;

export function diffBlocks(added: number, removed: number): DiffBlocks {
  const total = added + removed;
  if (total === 0) return { green: 0, red: 0, empty: BLOCKS };
  let green = Math.round((BLOCKS * added) / total);
  let red = Math.min(BLOCKS - green, Math.round((BLOCKS * removed) / total));
  if (removed > 0 && green === BLOCKS && red === 0) {
    green = BLOCKS - 1;
    red = 1;
  }
  return { green, red, empty: BLOCKS - green - red };
}
