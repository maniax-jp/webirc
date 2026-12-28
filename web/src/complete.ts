// nick の補完
import { isSpeech } from './log';
import { logOf, membersOf, networkOf } from './store';
import type { Conversation } from './types';

const nickChar = /[\w\-[\]\\`^{|}]/;

export interface Candidates {
  start: number; // 書きかけの nick が始まる位置
  found: string[];
}

/** caret の直前にある、書きかけの nick の候補を探す。names は、先に出したい順に並べて渡す */
export function findCandidates(text: string, caret: number, names: string[]): Candidates | null {
  const before = text.slice(0, caret);
  const word = before.search(/\S+$/);
  if (word < 0 || before.includes('://', word)) return null; // URL の途中では出さない
  // 「これはkuro」のように日本語に続けて書いても見つかるように、長いほうから順に試す。
  // ただし、英単語の途中からは探さない
  for (let i = word; i < caret; i++) {
    if (i > word && nickChar.test(text[i - 1] as string) && nickChar.test(text[i] as string)) continue;
    const typed = before.slice(i).toLowerCase();
    const found = names.filter((n) => n.toLowerCase().startsWith(typed));
    if (found.length) return { start: i, found };
  }
  return null;
}

/** 行の先頭なら「nick: 」、途中なら「nick 」の形にする */
export function filled(text: string, start: number, end: number, nick: string): string {
  const first = start === 0 || text[start - 1] === '\n';
  if (first) return `${nick}: `;
  return /^\s/.test(text.slice(end)) ? nick : `${nick} `;
}

/** 会話の相手の nick を、最近発言した人から順に並べる。自分は除く */
export function others(conv: Conversation): string[] {
  const own = networkOf(conv)?.nick;
  if (conv.kind === 'query') return [conv.name];
  const spoke = new Map<string, number>(); // 参加者を読み込んだ後の発言も数える
  for (const m of logOf(conv.id).value?.messages ?? []) if (isSpeech(m)) spoke.set(m.nick, m.id);
  const last = (m: { nick: string; spoke: number }) => Math.max(m.spoke, spoke.get(m.nick) ?? 0);
  return (membersOf(conv.id).value ?? [])
    .filter((m) => m.nick !== own)
    .toSorted((a, b) => last(b) - last(a))
    .map((m) => m.nick);
}
