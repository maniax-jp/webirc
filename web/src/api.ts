// サーバの API を呼ぶ
import { signal } from '@preact/signals';

/** ログインしていないとわかったら true になる */
export const loggedOut = signal(false);

/** サーバとつながっているか。つながっていれば、「見ている」の報告に使う番号が入る */
export const live = signal('');

/** サーバが、理由を付けて断った */
export class Refused extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

/** サーバに届かなかったか、返事が届かなかった */
export class Unreachable extends Error {}

const patience = 20_000; // 参加などは、IRC サーバの返事を 15 秒まで待つ

export async function call<T = unknown>(
  method: string,
  path: string,
  body?: unknown,
  wait = patience,
): Promise<T> {
  let response: Response;
  let text: string;
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), wait);
  try {
    response = await fetch(`api/${path}`, {
      method,
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: abort.signal,
      cache: 'no-store',
    });
    text = await response.text();
  } catch {
    throw new Unreachable('サーバにつながりません');
  } finally {
    clearTimeout(timer);
  }
  if (response.ok) return JSON.parse(text) as T;
  if (response.status === 401 && path !== 'login') loggedOut.value = true;
  if (response.status === 502 || response.status === 503 || response.status === 504) {
    throw new Unreachable('サーバが動いていません'); // 入れ替えの途中など
  }
  let message = '';
  try {
    message = (JSON.parse(text) as { error: string }).error;
  } catch {
    // サーバの手前(nginx など)が返した誤り
  }
  throw new Refused(response.status, message || `サーバが誤りを返しました(${response.status})`);
}

/** 失敗の理由を、利用者に見せる文にする */
export function reasonOf(e: unknown): string {
  if (e instanceof Refused || e instanceof Unreachable) return e.message;
  console.error(e);
  return `画面に問題が起きました(${e instanceof Error ? e.message : e})`;
}

/** 失敗しても困らない呼び出しの、catch に渡す。プログラムの誤りは見逃さない */
export function ignore(e: unknown): void {
  if (!(e instanceof Refused || e instanceof Unreachable)) throw e;
}
