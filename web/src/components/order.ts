// A layout's camera list after Arrange.

/**
 * all: the layout's cameras as saved. arranged: the cameras Arrange showed,
 * in their new order. shown: the cameras Arrange could show (running);
 * default: the arranged ones.
 *
 * The slots of cameras that were shown are filled by arranged, in turn; the
 * cameras not shown (switched off) keep theirs. Shown cameras taken out
 * leave no slot, and arranged cameras that did not fit (added) go at the end.
 */
export function mergeOrder(all: string[], arranged: string[], shown: Set<string> = new Set(arranged)): string[] {
  const out: string[] = [];
  let i = 0;
  for (const id of all) {
    if (!shown.has(id)) out.push(id);
    else if (i < arranged.length) out.push(arranged[i++]);
  }
  return out.concat(arranged.slice(i));
}
