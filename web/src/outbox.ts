// 送っている途中の発言。サーバが IRC に送り終えるまで、ここに置いておく
import { signal } from '@preact/signals';
import { call, reasonOf, Unreachable } from './api';
import { recall, remember } from './device';
import { go, openConv } from './router';
import type { SendResult } from './types';

export interface Pending {
  id: string; // サーバはこれを見て、同じ発言を 2 回送らないようにする
  conv: number;
  text: string;
  rest: string; // まだ送り終えていない分
  replace: boolean; // 送れない文字を「〓」に置き換えてよい
  since: number; // 最後に進んだ時刻
  problem?: string; // 送れなかった理由。あれば、再送するか取り消すかを選んでもらう
  unsendable?: string[]; // 送れない文字。あれば、置き換えるか直すかを選んでもらう
}

const patience = 30_000; // これだけ進まなければ「送れませんでした」にする
const retry = 5_000;

export const pending = signal<Pending[]>(
  // 閉じる前に送り終えていなかったもの。もう一度送るかどうかは、選んでもらう
  recall<Pending[]>('outbox', []).map((p) => ({
    ...p,
    problem: p.problem ?? '送れたかどうかを確かめられませんでした',
  })),
);

function store(list: Pending[]): void {
  pending.value = list;
  remember('outbox', list.length ? list : undefined);
}

const change = (id: string, more: Partial<Pending>) =>
  store(pending.value.map((p) => (p.id === id ? { ...p, ...more } : p)));

export const cancel = (id: string) => store(pending.value.filter((p) => p.id !== id));

export function send(conv: number, text: string): void {
  const p: Pending = { id: crypto.randomUUID(), conv, text, rest: text, replace: false, since: Date.now() };
  store([...pending.value, p]);
  post(p);
}

/** もう一度送る。replace なら、送れない文字を置き換える */
export function resend(id: string, replace?: boolean): void {
  change(id, {
    since: Date.now(),
    problem: undefined,
    unsendable: undefined,
    ...(replace ? { replace } : {}),
  });
  const p = pending.value.find((p) => p.id === id);
  if (p) post(p);
}

const waiting = (p: Pending) => !p.problem && !p.unsendable;

/** つなぎ直したときに呼ぶ。返事を受け取れなかったものを、もう一度頼む(サーバは二重に送らない) */
export function resume(): void {
  for (const p of pending.value) if (waiting(p)) post(p);
}

const posting = new Set<string>();

async function post(p: Pending): Promise<void> {
  if (posting.has(p.id)) return;
  posting.add(p.id);
  try {
    const body = { text: p.text, clientId: p.id, replace: p.replace };
    const result = await call<SendResult>('POST', `conversations/${p.conv}/send`, body);
    if (result.unsendable) change(p.id, { unsendable: result.unsendable });
    else if (!result.queued) cancel(p.id); // 命令が済んだか、前に送り終えていた
    if (result.open && openConv.value === p.conv) go(`#/c/${result.open}`);
  } catch (e) {
    if (e instanceof Unreachable) setTimeout(() => again(p.id), retry);
    else change(p.id, { problem: reasonOf(e) });
  } finally {
    posting.delete(p.id);
  }
}

function again(id: string): void {
  const p = pending.value.find((p) => p.id === id);
  if (p && waiting(p)) post(p);
}

/** サーバが 1 行送り終えた */
export function progress(e: { clientId?: string; rest?: string }): void {
  if (!e.clientId) return;
  if (e.rest) change(e.clientId, { rest: e.rest, since: Date.now() });
  else if (pending.value.some((p) => p.id === e.clientId)) cancel(e.clientId);
}

/** 受け付けた後で、IRC の接続が切れた */
export function failed(e: { clientId: string; rest: string }): void {
  change(e.clientId, { rest: e.rest, problem: '送る前に IRC の接続が切れました' });
}

setInterval(() => {
  const late = Date.now() - patience;
  for (const p of pending.value) {
    if (waiting(p) && p.since <= late) change(p.id, { problem: '送れませんでした' });
  }
}, 1_000);
