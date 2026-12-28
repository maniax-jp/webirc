// 送っている途中の発言。サーバが IRC に送り終えるまで、ここに置いておく
import { signal } from '@preact/signals';
import { call, live, reasonOf, Unreachable } from './api';
import { recall, remember } from './device';
import { go, openConv } from './router';
import type { SendResult } from './types';

export interface Pending {
  id: string; // サーバはこれを見て、同じ発言を 2 回送らないようにする
  conv: number;
  text: string;
  rest: string; // まだ送り終えていない分。入力欄に戻せる形
  replace: boolean; // 送れない文字を「〓」に置き換えてよい
  since: number; // 最後に進んだ時刻
  problem?: string; // 送れなかった理由。あれば、再送するか取り消すかを選んでもらう
  unsendable?: string[]; // 送れない文字。あれば、置き換えるか直すかを選んでもらう
}

const patience = 30_000; // これだけ進まなければ「送れませんでした」にする
const retry = 5_000;

export const pending = signal<Pending[]>(recall('outbox', []));

function store(list: Pending[]): void {
  pending.value = list;
  remember('outbox', list.length ? list : undefined);
}

const change = (id: string, more: Partial<Pending>) =>
  store(pending.value.map((p) => (p.id === id ? { ...p, ...more } : p)));

export const cancel = (id: string) => store(pending.value.filter((p) => p.id !== id));

export function send(conv: number, text: string): void {
  const id = crypto.randomUUID();
  store([...pending.value, { id, conv, text, rest: text, replace: false, since: Date.now() }]);
  work();
}

/** もう一度送る。replace なら、送れない文字を置き換える */
export function resend(id: string, replace = false): void {
  change(id, {
    since: Date.now(),
    problem: undefined,
    unsendable: undefined,
    ...(replace ? { replace } : {}),
  });
  accepted.delete(id);
  unsure.delete(id);
  quiet.delete(id);
  hurry();
  work();
}

const accepted = new Set<string>(); // サーバが受け付けた。送り終えた知らせを待っている
const unsure = new Set<string>(); // 送れたかどうかわからない。サーバに確かめる
const quiet = new Map<string, number>(); // 進まないまま過ぎた秒数。画面が止まっていた間は数えない

const waiting = (p: Pending) => !p.problem && !p.unsendable;
const next = () => pending.value.find((p) => unsure.has(p.id) || (waiting(p) && !accepted.has(p.id)));

/** つなぎ直したときに呼ぶ。知らせを受け取れなかったかもしれないので、すべて確かめ直す */
export function resume(): void {
  accepted.clear();
  for (const p of pending.value) if (!p.unsendable) unsure.add(p.id);
  hurry();
  work();
}

let working = false;
let hurry: () => void = () => {}; // やり直しを待つのをやめさせる

/** 1 つずつ順番にサーバに頼む。まとめて頼むと、届く順番が入れ替わることがある */
async function work(): Promise<void> {
  if (working) return;
  working = true;
  for (let p = next(); p; p = next()) {
    if (await deliver(p)) continue;
    // 届かなかった。先に次を送ると順番が変わるので、少し待って、同じものからやり直す
    await new Promise<void>((resolve) => {
      hurry = resolve;
      setTimeout(resolve, retry);
    });
  }
  working = false;
}

/** 2 回頼んでも、1 回しか送られないか。発言でない命令は、頼んだ回数だけ実行される */
const repeatable = (text: string) => /^([^/]|\/\/|\/(me|msg|notice)\s)/i.test(text);

/** サーバに頼む。サーバに届かなければ false を返す */
async function deliver(p: Pending): Promise<boolean> {
  const { id, conv, text, replace, problem } = p;
  // 時間がたった発言を勝手に送らないように、前に送り終えていたかだけを確かめる
  const check = problem !== undefined || Date.now() - p.since > patience;
  try {
    const body = { text, clientId: id, replace, check };
    const wait = repeatable(text) ? 10_000 : undefined;
    const result = await call<SendResult>('POST', `conversations/${conv}/send`, body, wait);
    unsure.delete(id);
    if (result.queued) {
      accepted.add(id);
      quiet.delete(id);
      if (problem) change(id, { problem: undefined }); // まだ順番を待っていた
    } else if (result.unsendable) {
      change(id, { unsendable: result.unsendable });
    } else if (check && !result.done) {
      change(id, { rest: result.rest ?? p.rest, problem: problem ?? '送れませんでした' });
    } else {
      cancel(id); // 前に送り終えていたか、命令が済んだ
    }
    if (result.open && openConv.value === conv) go(`#/c/${result.open}`);
  } catch (e) {
    if (e instanceof Unreachable && repeatable(text)) return false;
    unsure.delete(id);
    if (!problem) change(id, { problem: reasonOf(e) });
  }
  return true;
}

/** サーバが 1 行送り終えた */
export function progress(e: { clientId?: string; rest?: string }): void {
  const { clientId: id, rest } = e;
  if (!id || !pending.value.some((p) => p.id === id)) return;
  quiet.delete(id);
  if (rest) change(id, { rest, since: Date.now() });
  else cancel(id);
}

/** 受け付けた後で、IRC の接続が切れた */
export function failed(e: { clientId: string; rest: string }): void {
  change(e.clientId, { rest: e.rest, problem: '送る前に IRC の接続が切れました' });
}

setInterval(() => {
  for (const { id } of pending.value.filter(waiting)) {
    const seconds = (quiet.get(id) ?? 0) + 1;
    quiet.set(id, seconds);
    if (seconds * 1000 < patience) continue;
    quiet.delete(id);
    if (!live.value) change(id, { problem: '送れませんでした' });
    unsure.add(id); // 送れていたことがわかったら消す
    work();
  }
}, 1_000);
