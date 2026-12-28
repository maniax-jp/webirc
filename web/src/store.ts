// 会話と発言の状態
import { batch, computed, type Signal, signal } from '@preact/signals';
import { call, ignore } from './api';
import { isSpeech, sortConversations } from './log';
import { openConv } from './router';
import type { Conversation, Member, Message, Network, Page, Settings, State } from './types';

export const networks = signal<Network[]>([]);
export const conversations = signal<ReadonlyMap<number, Conversation>>(new Map());
export const settings = signal<Settings>({ keywords: [], stopwords: [], order: 'recent' });
export const device = signal(0); // この端末の番号
export const release = signal(''); // サーバで動いている webirc の版
export const alerts = signal<string[]>([]); // サーバで起きた異常
export const lastHighlight = signal(0); // キーワードに一致した、最後の発言の番号

export const sorted = computed(() =>
  sortConversations([...conversations.value.values()], settings.value.order),
);
export const totals = computed(() => {
  let unread = 0;
  let highlight = 0;
  for (const c of conversations.value.values()) {
    unread += c.unread;
    highlight += c.highlight;
  }
  return { unread, highlight };
});

/** アイコンに出す数字。読んでいない、キーワードと 1 対 1 の発言の数(internal/chat/notify.go と合わせる) */
export const badge = computed(() => {
  let sum = 0;
  for (const c of conversations.value.values()) sum += c.kind === 'query' ? c.unread : c.highlight;
  return sum;
});

/** 会話の発言のうち、読み込んである分。抜けのない、ひと続きの範囲 */
export interface Log {
  messages: Message[];
  older: boolean; // この前にもあるか
  newer: boolean; // この後にもあるか。過去の発言から開いたときだけ true になる
}

/** 命令への返事。保存されないので、画面を開いている間だけ出す */
export interface Reply {
  key: number;
  time: number;
  text: string;
  after: number; // この番号の発言の後に出す
}

const logs = new Map<number, Signal<Log | null>>();
const replies = new Map<number, Signal<Reply[]>>();
const members = new Map<number, Signal<Member[] | null>>();

function slot<T>(map: Map<number, Signal<T>>, id: number, initial: T): Signal<T> {
  let s = map.get(id);
  if (!s) {
    s = signal(initial);
    map.set(id, s);
  }
  return s;
}

export const logOf = (id: number) => slot<Log | null>(logs, id, null);
export const repliesOf = (id: number) => slot<Reply[]>(replies, id, []);
export const membersOf = (id: number) => slot<Member[] | null>(members, id, null);

let lastId = 0; // 受け取った最後の発言の番号
export const lastReceived = () => lastId;

let changed: (id: number) => void = () => {};
/** 状態が変わるたびに呼ぶ処理を決める。id は、発言が変わった会話の番号(なければ 0) */
export function onChange(f: (id: number) => void): void {
  changed = f;
}

// ---- サーバから届いたものを反映する ----

export function applyState(s: State): void {
  batch(() => {
    networks.value = s.networks;
    conversations.value = new Map(s.conversations.map((c) => [c.id, readHere(c)]));
    settings.value = s.settings;
    device.value = s.device;
    release.value = s.release;
    lastId = s.lastId;
    // 参加者は、必要になったら読み直す
    for (const [id, m] of members) if (m.value) refreshMembers(id);
  });
  changed(0);
}

/** 切れていた間の発言を足す */
export function applyMissed(list: Message[]): void {
  batch(() => {
    const byConv = Map.groupBy(list, (m) => m.conv);
    for (const [conv, messages] of byConv) append(conv, messages);
  });
}

/** 抜けが多すぎて補えないとき。読み込んであった分は捨てて、読み直す */
export async function applyGap(open: number): Promise<void> {
  for (const [id, log] of logs) {
    if (id === open || !log.value) continue;
    log.value = null;
    changed(id);
  }
  if (open) await loadLatest(open); // 読めるまでは、前の内容を出しておく
}

function append(conv: number, messages: Message[]): void {
  arriving.get(conv)?.push(...messages);
  const log = logs.get(conv);
  if (!log?.value || log.value.newer) return;
  const last = log.value.messages.at(-1)?.id ?? Number.NEGATIVE_INFINITY;
  const fresh = messages.filter((m) => m.id > last);
  if (!fresh.length) return;
  log.value = { ...log.value, messages: [...log.value.messages, ...fresh] };
  if (conv !== openConv.value) trim(conv);
  changed(conv);
}

/** 溜まりすぎた古い発言を手放す。要るときは、また読み込む */
export function trim(id: number, most = 500): void {
  const log = logs.get(id);
  if (log?.value && log.value.messages.length > most && !log.value.newer) {
    log.value = { ...log.value, messages: log.value.messages.slice(-300), older: true };
  }
}

export function applyMessage(e: { message: Message; unread: number; highlight: number }): void {
  lastId = Math.max(lastId, e.message.id);
  if (e.message.highlight) lastHighlight.value = e.message.id;
  append(e.message.conv, [e.message]);
  const c = conversations.value.get(e.message.conv);
  if (c) {
    const last = isSpeech(e.message) ? e.message : c.last;
    applyConversation({ ...c, unread: e.unread, highlight: e.highlight, last });
  }
  changed(0);
}

export function applyConversation(c: Conversation): void {
  conversations.value = new Map(conversations.value).set(c.id, c);
  changed(0);
}

export function applyRemoved(id: number): void {
  const next = new Map(conversations.value);
  next.delete(id);
  conversations.value = next;
  changed(id);
}

export function applyNetwork(n: Network): void {
  networks.value = networks.value.map((old) => (old.name === n.name ? n : old));
  changed(0);
}

export function applyRead(e: { id: number; readId: number; unread: number; highlight: number }): void {
  const c = conversations.value.get(e.id);
  if (c) applyConversation({ ...c, readId: e.readId, unread: e.unread, highlight: e.highlight });
}

export function applyMembers(e: { id: number; members: number }): void {
  const c = conversations.value.get(e.id);
  if (c && c.members !== e.members) applyConversation({ ...c, members: e.members });
  if (members.get(e.id)?.value) refreshMembers(e.id);
}

let replyKey = 0;
export function applyReply(e: { conv: number; time: number; text: string }): void {
  const list = repliesOf(e.conv);
  list.value = [...list.value.slice(-300), { key: ++replyKey, time: e.time, text: e.text, after: lastId }];
}

// ---- 読み込む ----

const page = 100;
const loading = new Set<number>();
const arriving = new Map<number, Message[]>(); // 最新の発言を読み込んでいる間に、届いた発言

const newest = new Map<number, Promise<void>>(); // 会話ごとの、最後に始めた読み込み

/** 会話の最新の発言を読み込む。重ねて呼ぶと、最後に始めたものだけを使い、どれもその結果を待つ */
export function loadLatest(id: number): Promise<void> {
  const loading = load(id);
  newest.set(id, loading);
  return loading;
}

async function load(id: number): Promise<void> {
  const fresh: Message[] = [];
  arriving.set(id, fresh);
  try {
    const got = await call<Page>('GET', `conversations/${id}/messages?limit=${page}`).catch((e) => {
      if (arriving.get(id) === fresh) throw e;
    });
    if (!got || arriving.get(id) !== fresh) return newest.get(id); // 後から始めたものに任せる
    // サーバが返事を作った後に届いた発言は、返事に入っていない
    const last = got.messages.at(-1)?.id ?? Number.NEGATIVE_INFINITY;
    const messages = [...got.messages, ...fresh.filter((m) => m.id > last)];
    logOf(id).value = { messages, older: got.older, newer: false };
    changed(id);
  } finally {
    if (arriving.get(id) === fresh) arriving.delete(id);
  }
}

/** さらに前の発言を読み込む */
export async function loadOlder(id: number, limit = page): Promise<void> {
  const log = logOf(id);
  const first = log.value?.messages[0];
  if (!log.value?.older || !first || loading.has(id)) return;
  loading.add(id);
  try {
    const got = await call<Page>('GET', `conversations/${id}/messages?before=${first.id}&limit=${limit}`);
    // 待っている間に、読み直されて別の範囲になっていたら捨てる
    if (log.value?.messages[0]?.id !== first.id) return;
    log.value = { ...log.value, messages: [...got.messages, ...log.value.messages], older: got.older };
  } finally {
    loading.delete(id);
  }
}

const covers = (log: Log | null, id: number) => {
  const { messages } = log ?? { messages: [] };
  return messages.length > 0 && (messages[0] as Message).id <= id && id <= (messages.at(-1) as Message).id;
};

/** 指定した発言が入る範囲を読み込む。最新の発言まで続いていれば、普段の範囲に含めて null を返す */
export async function loadAround(id: number, message: number): Promise<Log | null> {
  const latest = logOf(id);
  if (covers(latest.value, message)) return null;
  const got = await call<Page>('GET', `conversations/${id}/messages?around=${message}&limit=${page}`);
  return joined(id, { messages: got.messages, older: got.older, newer: got.newer });
}

/** 途中の範囲を、前か後に広げる。最新の発言につながったら、普段の範囲に含めて null を返す */
export async function extend(id: number, log: Log, to: 'before' | 'after'): Promise<Log | null> {
  const edge = (to === 'before' ? log.messages[0] : log.messages.at(-1)) as Message;
  const got = await call<Page>('GET', `conversations/${id}/messages?${to}=${edge.id}&limit=${page}`);
  if (to === 'before') return { ...log, messages: [...got.messages, ...log.messages], older: got.older };
  return joined(id, { ...log, messages: [...log.messages, ...got.messages], newer: got.newer });
}

function joined(id: number, log: Log): Log | null {
  const latest = logOf(id);
  const last = log.messages.at(-1)?.id ?? Number.NEGATIVE_INFINITY;
  if (log.newer && !covers(latest.value, last)) return log;
  const rest = latest.value?.messages.filter((m) => m.id > last) ?? [];
  latest.value = { messages: [...log.messages, ...rest], older: log.older, newer: false };
  return null;
}

/** 参加者を読み込む。続けて変わることが多いので、2 回目からは少し待ってまとめる */
const waiting = new Set<number>();
export function refreshMembers(id: number): void {
  if (waiting.has(id)) return;
  waiting.add(id);
  const read = async () => {
    waiting.delete(id);
    try {
      membersOf(id).value = (await call<{ members: Member[] }>('GET', `conversations/${id}/members`)).members;
    } catch (e) {
      ignore(e); // つながったときに読み直す
    }
  };
  setTimeout(read, membersOf(id).peek() ? 200 : 0);
}

/** まだ読み込んでいない会話を、先に読んでおく。すぐに開けて、通信できないときにも読めるようになる */
export async function prefetch(): Promise<void> {
  for (const c of sortConversations([...conversations.value.values()], 'recent').slice(0, 30)) {
    if (!logOf(c.id).value) await loadLatest(c.id);
  }
}

const reads = new Map<number, number>(); // この端末で、どこまで読んだか

/** ここまで読んだことを、サーバと自分の画面に伝える */
export function markRead(id: number, message: number): void {
  const c = conversations.value.get(id);
  if (!c || message <= c.readId) return;
  applyConversation({ ...c, readId: message, unread: 0, highlight: 0 });
  reads.set(id, message);
  sendRead(id, message);
}

// 届かなければ、つなぎ直したときに伝え直す
const sendRead = (id: number, message: number) =>
  call('POST', `conversations/${id}/read`, { id: message }).catch(ignore);

/** サーバに伝わっていなかった既読を反映する */
function readHere(c: Conversation): Conversation {
  const read = reads.get(c.id) ?? 0;
  if (read <= c.readId) return c;
  sendRead(c.id, read); // 未読の数は、この返事の知らせで正しくなる
  return { ...c, readId: read };
}

export const networkOf = (c: Conversation) => networks.value.find((n) => n.name === c.network);

// ---- 端末に保存した内容 ----

export interface Saved {
  state: Pick<State, 'networks' | 'conversations' | 'settings' | 'lastId' | 'device'>;
  logs: [number, Log][];
}

export const snapshot = (): Saved['state'] => ({
  networks: networks.value,
  conversations: [...conversations.value.values()],
  settings: settings.value,
  lastId,
  device: device.value,
});

/** 端末に残す発言は、会話ごとに最新の一部だけにする */
const kept = 200;
export function logToSave(id: number): Log | null {
  const log = logs.get(id)?.value;
  if (!log || log.newer) return null;
  const cut = log.messages.length > kept;
  return { messages: cut ? log.messages.slice(-kept) : log.messages, older: log.older || cut, newer: false };
}

export function restore(saved: Saved): void {
  batch(() => {
    networks.value = saved.state.networks;
    conversations.value = new Map(saved.state.conversations.map((c) => [c.id, c]));
    settings.value = saved.state.settings;
    device.value = saved.state.device;
    lastId = saved.state.lastId;
    for (const [id, log] of saved.logs) logOf(id).value = log;
  });
}
