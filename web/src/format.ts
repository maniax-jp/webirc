// biome-ignore-all lint/suspicious/noControlCharactersInRegex: IRC の飾りは制御文字で表される

// 発言の本文を、文字の飾りと URL で区切る

export interface Style {
  bold?: boolean;
  italic?: boolean;
  underline?: boolean;
  strike?: boolean;
  mono?: boolean;
  reverse?: boolean;
  fg?: number; // 0〜15
  bg?: number;
}

export interface Piece {
  text: string;
  style: Style;
  url?: string;
  mark?: boolean; // キーワードに一致した部分
}

const codes =
  /[\x02\x0f\x11\x16\x1d\x1e\x1f]|\x03(?:(\d{1,2})(?:,(\d{1,2}))?)?|\x04(?:[0-9a-f]{6}(?:,[0-9a-f]{6})?)?/gi;

const toggles: Record<string, keyof Style> = {
  '\x02': 'bold',
  '\x11': 'mono',
  '\x16': 'reverse',
  '\x1d': 'italic',
  '\x1e': 'strike',
  '\x1f': 'underline',
};

/** 飾りの制御文字を読み取り、同じ飾りが続く部分ごとに分ける */
export function parseFormat(body: string): Piece[] {
  const pieces: Piece[] = [];
  let style: Style = {};
  let start = 0;
  const add = (end: number) => {
    // 飾りとして扱わない制御文字は、画面に出さない
    const text = body.slice(start, end).replace(/[\x00-\x08\x0b-\x1f\x7f]/g, '');
    if (text) pieces.push({ text, style });
  };
  for (const m of body.matchAll(codes)) {
    add(m.index);
    start = m.index + m[0].length;
    const code = m[0][0] as string;
    const toggle = toggles[code];
    if (toggle) {
      style = { ...style, [toggle]: !style[toggle] };
    } else if (code === '\x0f') {
      style = {};
    } else if (code === '\x03') {
      const { fg: _fg, bg, ...rest } = style;
      style = rest;
      if (m[1] !== undefined) {
        style = { ...rest, ...color('fg', m[1]), ...(m[2] === undefined ? { bg } : color('bg', m[2])) };
      }
    }
  }
  add(body.length);
  return pieces;
}

function color(name: 'fg' | 'bg', digits: string): Style {
  const n = Number(digits);
  return n <= 15 ? { [name]: n } : {}; // 99 は「元の色」。16〜98 は使われることがないので、元の色で表示する
}

// 「http」の h を省いた書き方も読む。日本語の文がすぐ後に続くことがあるので、URL に使える半角の文字だけを拾う
const urls = /\b(?:h?ttps?):\/\/[\w\-.~:/?#[\]@!$&'()*+,;=%]+/gi;

/** 文の中の URL の位置を返す。末尾の句読点と、対になっていない閉じかっこは含めない */
export function findUrls(text: string): { start: number; end: number; url: string }[] {
  const found = [];
  for (const m of text.matchAll(urls)) {
    let s = m[0];
    for (;;) {
      const last = s.at(-1) as string;
      const unbalanced =
        (last === ')' && count(s, ')') > count(s, '(')) || (last === ']' && count(s, ']') > count(s, '['));
      if (!unbalanced && !".,:;!?'*".includes(last)) break;
      s = s.slice(0, -1);
    }
    const url = s.replace(/^h?ttp(s?)/i, (_, tls: string) => `http${tls.toLowerCase()}`);
    if (/^https?:\/\/[^/]/.test(url)) found.push({ start: m.index, end: m.index + s.length, url });
  }
  return found;
}

const count = (s: string, c: string) => s.split(c).length - 1;

/** キーワードに一致した部分の位置を返す。大文字と小文字は区別しない */
export function findWords(text: string, words: string[]): { start: number; end: number }[] {
  const lower = text.toLowerCase();
  if (lower.length !== text.length) return []; // 小文字にすると長さが変わる文字がある。位置がずれるので示さない
  const found: { start: number; end: number }[] = [];
  for (const word of words) {
    const w = word.toLowerCase();
    for (let i = lower.indexOf(w); w && i >= 0; i = lower.indexOf(w, i + w.length)) {
      found.push({ start: i, end: i + w.length });
    }
  }
  return found;
}

/** 本文を、画面に出す部分ごとに分ける。words があれば、その語に印を付ける */
export function parseBody(body: string, words: string[] = []): Piece[] {
  const styled = parseFormat(body);
  const text = styled.map((p) => p.text).join('');
  const links = findUrls(text);
  const marks = findWords(text, words);
  if (!links.length && !marks.length) return styled;
  // 飾り、URL、キーワードの境目のすべてで区切る
  const cuts = new Set<number>();
  for (const r of [...links, ...marks]) cuts.add(r.start).add(r.end);
  const edges = [...cuts].sort((a, b) => a - b);
  const pieces: Piece[] = [];
  let at = 0;
  for (const p of styled) {
    const end = at + p.text.length;
    const inner = [at, ...edges.filter((e) => e > at && e < end), end];
    for (let i = 0; i + 1 < inner.length; i++) {
      const from = inner[i] as number;
      const to = inner[i + 1] as number;
      const inside = (r: { start: number; end: number }) => r.start <= from && to <= r.end;
      pieces.push({
        text: text.slice(from, to),
        style: p.style,
        url: links.find(inside)?.url,
        mark: marks.some(inside) || undefined,
      });
    }
    at = end;
  }
  return pieces;
}

/** 一覧などに出すために、飾りを除いた文にする */
export function plain(body: string): string {
  return parseFormat(body)
    .map((p) => p.text)
    .join('');
}

/** nick ごとに決まった色の番号(1〜6)を返す */
export function nickColor(nick: string): number {
  let h = 3034; // よくある名前で、色が偏らなかった値
  for (const c of nick.toLowerCase()) h = Math.imul(h ^ (c.codePointAt(0) as number), 0x01000193);
  // 似た名前でも違う色になるように、よくかき混ぜる
  h = Math.imul(h ^ (h >>> 15), 0x85ebca6b);
  h ^= h >>> 13;
  return ((h >>> 0) % 6) + 1;
}
