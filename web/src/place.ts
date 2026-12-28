// 一覧の、見ている位置を保つ
import { useEffect, useLayoutEffect, useRef } from 'preact/hooks';

interface Place {
  ids: string[]; // 上端に見えている行と、その後に続く行
  offset: number; // 先頭の行の、上に隠れている分
}

const manyRows = 200;

/** 行を押して移った先から、戻ってきたところか */
export const returned = () => history.state?.place !== undefined;

/**
 * 一覧の、スクロールする欄に付ける ref を返す。行には data-id を付けておく。
 * - 中身が変わっても、見ている行の位置が動かない。いちばん上を見ているときは、いちばん上のまま
 * - 行を押して移った先から戻ると、同じ行を見せる。読み終えて消えていれば、その次に残っている行を見せる
 */
export function usePlace(content: unknown) {
  const box = useRef<HTMLDivElement>(null);
  const drawn = useRef<unknown>(undefined);
  const back = useRef<Place | null>(history.state?.place ?? null); // まだ見せていない、戻る位置
  const now = box.current && drawn.current !== content ? placeOf(box.current) : null;
  useLayoutEffect(() => {
    drawn.current = content;
    const place = now ?? back.current;
    if (box.current && place && show(box.current, place)) back.current = null;
  }, [content]);
  useEffect(() => {
    const element = box.current;
    const keep = () => {
      const place = element && placeOf(element);
      history.replaceState({ ...history.state, place }, ''); // 次の画面に移る直前の履歴に残る
    };
    element?.addEventListener('click', keep);
    return () => element?.removeEventListener('click', keep);
  }, []);
  return box;
}

function placeOf(box: HTMLElement): Place | null {
  if (box.scrollTop <= 0) return null;
  const { top } = box.getBoundingClientRect();
  const rows = [...box.querySelectorAll<HTMLElement>('[data-id]')];
  const first = rows.findIndex((r) => r.getBoundingClientRect().bottom > top);
  const row = rows[first];
  if (!row) return null;
  const ids = rows.slice(first, first + manyRows).map((r) => r.dataset.id as string);
  return { ids, offset: top - row.getBoundingClientRect().top };
}

/** その行を上端に出す。どの行も残っていなければ false を返す */
function show(box: HTMLElement, { ids, offset }: Place): boolean {
  for (const [i, id] of ids.entries()) {
    const row = box.querySelector(`[data-id="${id}"]`);
    if (!row) continue;
    // 別の行になったときは、その行のまとまりの見出しから見せる
    const target = i ? (row.closest('section') ?? row) : row;
    const distance = target.getBoundingClientRect().top - box.getBoundingClientRect().top;
    box.scrollTop += distance + (i ? 0 : offset);
    return true;
  }
  return false;
}
