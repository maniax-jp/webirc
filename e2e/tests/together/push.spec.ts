// 通知: 表示、押したときの移動、アイコンの数字、設定の画面
import type { BrowserContext, Page, Worker } from '@playwright/test';
import { type Api, arrived, expect, openRoom, said, site, test } from '../../lib/site.ts';

/** Service Worker の中で使うもの。画面の型とは一緒に読み込めないので、使う分だけを書く */
type Scope = EventTarget & {
  registration: ServiceWorkerRegistration;
  NotificationEvent: new (type: string, init: { notification?: Notification }) => Event;
  badge?: number;
  shown: number; // 表示が済んだ通知の数
};

/** 通知を許可した PC */
const allowed = { permissions: ['notifications'] };

async function serviceWorker(page: Page): Promise<Worker> {
  await page.evaluate(() => navigator.serviceWorker.ready);
  const context = page.context();
  const worker = context.serviceWorkers()[0] ?? (await context.waitForEvent('serviceworker'));
  await worker.evaluate(() => {
    const scope = globalThis as unknown as Scope;
    const show = scope.registration.showNotification.bind(scope.registration);
    scope.shown = 0;
    scope.registration.showNotification = async (...args) => {
      await show(...args);
      scope.shown++;
    };
  });
  return worker;
}

/** サーバから通知が届いたことにして、表示されるまで待つ。内容は internal/push が作るものと同じ形 */
async function deliver(
  page: Page,
  conv: number,
  message: number,
  title: string,
  body: string,
): Promise<void> {
  const navigate = `${site}#/c/${conv}/${message}`;
  const data = { navigate, conv, message, badge: 3 };
  const notification = { title, body, navigate, lang: 'ja', tag: `${conv}-${message}`, app_badge: '3', data };
  const payload = { web_push: 8030, app_badge: '3', notification };
  const cdp = await page.context().newCDPSession(page);
  const registered = new Promise<string>((resolve) => {
    cdp.on('ServiceWorker.workerRegistrationUpdated', ({ registrations }) => {
      const found = registrations.find((r) => r.scopeURL === site && !r.isDeleted);
      if (found) resolve(found.registrationId);
    });
  });
  await cdp.send('ServiceWorker.enable');
  const registrationId = await registered;
  // 表示の途中で一覧を取ると、Chrome が通知を忘れてしまう。済んだことは、数で確かめる
  const worker = page.context().serviceWorkers()[0] as Worker;
  const count = () => worker.evaluate(() => (globalThis as unknown as Scope).shown);
  const before = await count();
  await cdp.send('ServiceWorker.deliverPushMessage', {
    origin: new URL(site).origin,
    registrationId,
    data: JSON.stringify(payload),
  });
  await expect.poll(count).toBe(before + 1);
}

const shown = (worker: Worker) =>
  worker.evaluate(async () => {
    const { registration } = globalThis as unknown as Scope;
    return (await registration.getNotifications()).map((n) => `${n.title}|${n.body}`);
  });

/** 表示された通知を押したことにする */
const press = (worker: Worker) =>
  worker.evaluate(async () => {
    const scope = globalThis as unknown as Scope;
    const [notification] = await scope.registration.getNotifications();
    scope.dispatchEvent(new scope.NotificationEvent('notificationclick', { notification }));
  });

async function messagesOf(api: Api, id: number): Promise<{ id: number; body: string }[]> {
  const path = `conversations/${id}/messages?limit=500`;
  return (await api.call<{ messages: { id: number; body: string }[] }>('GET', path)).messages;
}

/** アイコンの数字を変える呼び出しを、記録に置き換える */
async function watchBadge(context: BrowserContext): Promise<void> {
  await context.addInitScript(() => {
    navigator.setAppBadge = async (n) => {
      document.documentElement.dataset.badge = String(n);
    };
  });
}

test('T85 通知を押すと、その発言が見える位置に出る', async ({ kuro, room, api, open }) => {
  await kuro.flood(
    room.name,
    Array.from({ length: 400 }, (_, i) => `発言 ${i + 1}`),
  );
  await arrived(api, room, '発言 400');
  const messages = await messagesOf(api, room.id);
  const idOf = (text: string) => messages.find((m) => m.body === text)?.id as number;

  const pc = await open('pc', allowed);
  await pc.goto(`${site}#/settings`);
  const worker = await serviceWorker(pc);
  for (const text of ['発言 40', '発言 390']) {
    await deliver(pc, room.id, idOf(text), room.name, `${kuro.nick}: ${text}`);
    await expect.poll(() => shown(worker)).toEqual([`${room.name}|${kuro.nick}: ${text}`]);
    await press(worker);
    await expect(said(pc, text)).toBeInViewport();
    await expect(pc.locator('.m.found p')).toHaveText(text);
    expect(await shown(worker)).toEqual([]);
  }
  // 古い発言のまわりから、下へたどると、抜けなく最新までつながる
  await pc.goto(`${site}#/c/${room.id}/${idOf('発言 40')}`);
  await expect(said(pc, '発言 40')).toBeInViewport();
  await expect(said(pc, '発言 400')).toHaveCount(0);
  await pc.locator('.log').evaluate(async (log) => {
    for (let i = 0; i < 600 && log.scrollTop < -1; i++) {
      log.scrollTop += 400;
      await new Promise(requestAnimationFrame);
      await new Promise(requestAnimationFrame);
    }
  });
  await expect(said(pc, '発言 400')).toBeInViewport();
  const lines = await pc.locator('.log .m:not(.sys) p').allTextContents();
  const start = Number(lines[0]?.slice(3));
  expect(lines).toEqual(Array.from({ length: 401 - start }, (_, i) => `発言 ${start + i}`));
  // つながった後は、新しい発言も出る
  kuro.say(room.name, 'つながった後');
  await expect(said(pc, 'つながった後')).toBeInViewport();
});

test('T85 過去の発言を開いているとき、「最新へ」で最新に戻る', async ({ kuro, room, api, phone }) => {
  await kuro.flood(
    room.name,
    Array.from({ length: 300 }, (_, i) => `発言 ${i + 1}`),
  );
  await arrived(api, room, '発言 300');
  const messages = await messagesOf(api, room.id);
  const old = messages.find((m) => m.body === '発言 50')?.id as number;
  await phone.goto(`${site}#/c/${room.id}/${old}`); // iPhone では、通知から直接この形で開く
  await expect(said(phone, '発言 50')).toBeInViewport();
  await phone.getByRole('button', { name: '最新へ' }).click();
  await expect(said(phone, '発言 300')).toBeVisible();
  await expect(phone.locator('.m.found')).toHaveCount(0);
});

test('T86 アイコンの数字が、読んでいないキーワードと 1 対 1 の数になる', async ({
  kuro,
  room,
  api,
  open,
}) => {
  const pc = await open('pc', allowed);
  await watchBadge(pc.context());
  await pc.goto(`${site}#/settings`);
  const number = () => pc.evaluate(() => Number(document.documentElement.dataset.badge));
  await expect.poll(number).not.toBeNaN();
  // ほかのテストの分も数えるので、増えた数と減った数で確かめる
  kuro.say(room.name, 'たろう、いる?', '関係ない話');
  kuro.say('Taro', '1 対 1 の話', 'もう 1 つ');
  const query = pc.getByRole('link', { name: new RegExp(`^${kuro.nick}`) });
  await expect(query.locator('.badge')).toHaveText('2');
  await expect(pc.locator('.row', { hasText: room.name }).locator('.badge')).toHaveText('2');
  const before = await number();
  expect(before).toBeGreaterThanOrEqual(3);

  // 通知が届くと、サーバが数えた数字になり、読むと、残りの数になる
  const worker = await serviceWorker(pc);
  await worker.evaluate(() => {
    navigator.setAppBadge = (n) => {
      (globalThis as unknown as Scope).badge = n;
      return new Promise(() => {}); // 終わらなくても、通知は出す
    };
  });
  const id = Number((await query.getAttribute('href'))?.split('/').at(-1));
  const last = (await messagesOf(api, id)).at(-1)?.id as number;
  await deliver(pc, id, last, kuro.nick, '1 対 1 の話');
  await expect.poll(() => worker.evaluate(() => (globalThis as unknown as Scope).badge)).toBe(3);
  await expect.poll(() => shown(worker)).toEqual([`${kuro.nick}|1 対 1 の話`]);
  // iPhone が自分で表示した通知。data がない
  await worker.evaluate(
    (tag) => (globalThis as unknown as Scope).registration.showNotification('iPhone', { tag }),
    `${id}-${last - 1}`,
  );
  await expect.poll(() => shown(worker)).toHaveLength(2);
  await query.click();
  await expect(query.locator('.badge')).toHaveCount(0);
  await expect.poll(number).toBeLessThanOrEqual(before - 2);
  // 読んだ発言の通知は、片付ける
  await expect.poll(() => shown(worker)).toEqual([]);
  await openRoom(pc, room);
  await expect(pc.locator('.row', { hasText: room.name }).locator('.badge')).toHaveCount(0);
  await api.call('DELETE', `conversations/${id}`);
});

test('T91 通知を使えないブラウザには、ホーム画面に追加する手順を出す', async ({ phone, pc }) => {
  await phone.goto(`${site}#/settings`);
  await expect(phone.getByText('「ホーム画面に追加」を選び')).toBeVisible();
  await expect(phone.getByRole('button', { name: '通知を受け取る' })).toHaveCount(0);
  await pc.goto(`${site}#/settings`);
  await expect(pc.getByText('ホーム画面に追加')).toHaveCount(0);
});

test('T83 端末から登録の返事がなければ、待つのをやめて理由を示す', async ({ open }) => {
  const pc = await open('pc', allowed);
  await pc.addInitScript(() => {
    PushManager.prototype.subscribe = () => new Promise(() => {}); // iOS のシミュレータは、こうなる
  });
  await pc.clock.install();
  await pc.goto(`${site}#/settings`);
  const start = pc.getByRole('button', { name: '通知を受け取る' });
  await start.click();
  await expect(pc.getByRole('button', { name: '登録しています…' })).toBeDisabled();
  await pc.waitForTimeout(500);
  await pc.clock.fastForward('00:20');
  await expect(pc.getByText('通知を登録できませんでした(端末から返事がありません)')).toBeVisible();
  await expect(start).toBeEnabled(); // もう一度試せる
});

test('T83 この端末で通知を受け取るかを、選べる', async ({ open }) => {
  const pc = await open('pc', allowed);
  // 試験の環境から Google には登録できないので、登録だけを偽物にする
  await pc.addInitScript(() => {
    let current: unknown = null;
    PushManager.prototype.getSubscription = async () => current as PushSubscription | null;
    PushManager.prototype.subscribe = async (options) => {
      const p256dh = String(options?.applicationServerKey);
      const text = p256dh.replaceAll('-', '+').replaceAll('_', '/');
      const key = Uint8Array.from(atob(text), (c) => c.charCodeAt(0));
      const keys = { p256dh, auth: 'AAAAAAAAAAAAAAAAAAAAAA' }; // 形だけ正しい鍵
      const endpoint = 'https://push.invalid/device';
      current = {
        options: { applicationServerKey: key.buffer },
        toJSON: () => ({ endpoint, keys }),
        unsubscribe: async () => {
          current = null;
          return true;
        },
      };
      return current as PushSubscription;
    };
  });
  const calls: string[] = [];
  pc.on('request', (r) => {
    if (r.url().includes('/push/')) calls.push(`${r.method()} ${r.url().split('/push/')[1]}`);
  });
  await pc.goto(`${site}#/settings`);
  await pc.getByRole('button', { name: '通知を受け取る' }).click();
  await expect(pc.getByRole('button', { name: '試しに送る' })).toBeVisible();
  expect(calls).toEqual(['GET key', 'PUT subscription']);
  await pc.getByRole('button', { name: '試しに送る' }).click();
  await expect(pc.getByText('通知を送れませんでした')).toBeVisible({ timeout: 20_000 }); // 送り先が実在しない
  // 次に開いたときに、登録し直す
  calls.length = 0;
  await pc.reload();
  await expect(pc.getByRole('button', { name: '試しに送る' })).toBeVisible();
  await expect.poll(() => calls).toEqual(['GET key', 'PUT subscription']);
  await pc.getByRole('button', { name: '受け取るのをやめる' }).click();
  await expect(pc.getByRole('button', { name: '通知を受け取る' })).toBeVisible();
  expect(calls.at(-1)).toBe('DELETE subscription');
});
