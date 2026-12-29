// 発言を、画面に並べる形にする
import type { Conversation, Message, Settings } from './types';

export type Item =
  | { type: 'day'; key: string; text: string }
  | { type: 'unread'; key: string }
  | { type: 'message'; key: string; message: Message; cont: boolean } // cont は、同じ人の続きか、続いた出来事
  | { type: 'moves'; key: string; messages: Message[]; cont: boolean }; // 続いた入退室

const contGap = 5 * 60 * 1000;

export const isSpeech = (m: Message) => m.kind === 'privmsg' || m.kind === 'notice' || m.kind === 'action';
const isMove = (m: Message) =>
  m.kind === 'join' || m.kind === 'part' || m.kind === 'quit' || m.kind === 'nick';

/** 会話の流れを追うのに要らない出来事: ほかの人の参加、退出、切断と、モードの変更 */
export const isMinor = (m: Message) =>
  m.kind === 'mode' || (!m.self && (m.kind === 'join' || m.kind === 'part' || m.kind === 'quit'));

/** unreadAfter より後の最初の発言の前に、「ここから未読」の線を入れる */
export function arrange(messages: Message[], unreadAfter: number | null): Item[] {
  const items: Item[] = [];
  let day = '';
  let prev: Message | null = null; // すぐ上の行。間に線があれば null
  let lined = unreadAfter === null;
  for (const m of messages) {
    const today = dayText(m.time);
    if (today !== day) {
      items.push({ type: 'day', key: `day${m.id}`, text: today });
      day = today;
      prev = null;
    }
    if (!lined && m.id > (unreadAfter as number) && isSpeech(m) && !m.self) {
      if (items.some((i) => i.type !== 'day')) items.push({ type: 'unread', key: 'unread' });
      lined = true;
      prev = null;
    }
    const last = items.at(-1);
    if (isMove(m) && last?.type === 'moves') {
      last.messages.push(m);
      continue;
    }
    const cont = prev !== null && follows(prev, m);
    items.push(
      isMove(m)
        ? { type: 'moves', key: `m${m.id}`, messages: [m], cont }
        : { type: 'message', key: `m${m.id}`, message: m, cont },
    );
    prev = m;
  }
  return items;
}

/** すぐ上の行と、続けて見せるか */
function follows(prev: Message, m: Message): boolean {
  if (!isSpeech(m) || !isSpeech(prev)) return isSpeech(m) === isSpeech(prev);
  return prev.nick === m.nick && m.time - prev.time <= contGap;
}

/** 入退室などの出来事を、文にする */
export function describe(m: Message): string {
  const reason = m.body ? `(${m.body})` : '';
  switch (m.kind) {
    case 'join':
      return `${m.nick} が参加`;
    case 'part':
      return `${m.nick} が退出${reason}`;
    case 'quit':
      return `${m.nick} が切断${reason}`;
    case 'nick':
      return `${m.nick} が ${m.target} に改名`;
    case 'mode':
      return `${m.nick} がモードを変更: ${m.body}`;
    case 'topic':
      return m.body ? `${m.nick} がトピックを変更: ${m.body}` : `${m.nick} がトピックを消去`;
    case 'kick':
      return `${m.nick} が ${m.target} をキック${reason}`;
    case 'invite':
      return `${m.nick} が ${m.body} に招待しています`;
    case 'disconnect':
      return `IRC から切断されました${reason}`;
    default:
      return m.body;
  }
}

const pad = (n: number) => String(n).padStart(2, '0');

export function clock(time: number): string {
  const d = new Date(time);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

const week = ['日', '月', '火', '水', '木', '金', '土'];

export function dayText(time: number): string {
  const d = new Date(time);
  const year = d.getFullYear() === new Date().getFullYear() ? '' : `${d.getFullYear()}年`;
  return `${year}${d.getMonth() + 1}月${d.getDate()}日(${week[d.getDay()]})`;
}

/** 一覧に出す、最後の発言の時刻。今日なら時刻、昨日なら「昨日」、それより前なら日付 */
export function shortTime(time: number, now = Date.now()): string {
  const d = new Date(time);
  const midnight = new Date(now).setHours(0, 0, 0, 0);
  if (time >= midnight) return clock(time);
  if (time >= new Date(midnight).setDate(new Date(midnight).getDate() - 1)) return '昨日';
  const year = d.getFullYear() === new Date(now).getFullYear() ? '' : `${d.getFullYear()}/`;
  return `${year}${d.getMonth() + 1}/${d.getDate()}`;
}

/** 日付と時刻。キーワードや検索の結果に使う */
export function longTime(time: number, now = Date.now()): string {
  const short = shortTime(time, now);
  return short.includes(':') ? short : `${short} ${clock(time)}`;
}

/**
 * 最後の発言の新しい順に比べる。時計は合わせ直したときに戻ることがあるので、届いた順(番号の順)で比べる。
 * 取り込んだ過去ログ(負の番号)どうしだけは、番号が時刻の順とは限らないので、時刻で比べる
 */
function byLast({ last: a }: Conversation, { last: b }: Conversation): number {
  if (!a || !b) return Number(!a) - Number(!b);
  return a.id < 0 && b.id < 0 ? b.time - a.time : b.id - a.id;
}

/** 会話を並べる。recent は未読のあるもの、新しい発言のあるものの順。fixed は設定ファイルの順 */
export function sortConversations(list: Conversation[], order: Settings['order']): Conversation[] {
  const fixed = (a: Conversation, b: Conversation) => a.order - b.order || a.id - b.id;
  if (order === 'fixed') return list.toSorted(fixed);
  return list.toSorted((a, b) => Number(b.unread > 0) - Number(a.unread > 0) || byLast(a, b) || fixed(a, b));
}
