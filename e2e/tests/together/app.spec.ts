// アプリとしての動き: オフライン、ログアウト、インストール、2 つの共存
import net from 'node:net';
import { type BrowserContext, chromium } from '@playwright/test';
import {
  compose,
  expect,
  openRoom,
  otherSite,
  password,
  said,
  shown,
  site,
  test,
  texts,
} from '../../lib/site.ts';

for (const kind of ['phone', 'pc'] as const) {
  test(`T79 通信できない状態で開いても、前回の内容が読める(${kind})`, async ({
    kuro,
    room,
    api,
    line,
    open,
  }) => {
    const page = await open(kind, { proxy: line.proxy });
    await openRoom(page, room);
    kuro.say(room.name, ...Array.from({ length: 30 }, (_, i) => `前回の内容 ${i + 1}`));
    await expect(said(page, '前回の内容 30')).toBeVisible();
    await api.untilRead(room.id);
    await page.evaluate(() => navigator.serviceWorker.ready);
    await page.waitForTimeout(2500); // 端末への保存は、少し遅れて行う
    const context = page.context();
    await page.close();
    line.cut();

    const again = await context.newPage();
    const start = Date.now();
    await openRoom(again, room);
    await shown(again, '前回の内容 30');
    // つながるのを待たずに出す。GitHub の機械では、ほかのブラウザの起動と重なって、読み込みだけで 2 秒ほどかかる
    expect(Date.now() - start).toBeLessThan(process.env.CI ? 5000 : 2000);
    expect(await texts(again)).toHaveLength(30);
    await expect(again.getByText('前回の内容を表示しています')).toBeVisible();

    // つながったら、続きが抜けなく届く
    kuro.say(room.name, '閉じている間');
    line.restore();
    await expect(said(again, '閉じている間')).toBeVisible({ timeout: 15_000 });
    expect(await texts(again)).toHaveLength(31);
    await expect(again.getByText('前回の内容を表示しています')).toHaveCount(0);
  });
}

/** 端末に残っているものを、文字にして返す */
const kept = (context: BrowserContext, url: string) =>
  context.pages()[0]?.evaluate(async (path) => {
    const db = await new Promise<IDBDatabase>((resolve) => {
      const request = indexedDB.open(`webirc:${path}`);
      request.onsuccess = () => resolve(request.result);
    });
    const saved = await new Promise((resolve) => {
      const request = db.transaction('saved').objectStore('saved').getAll();
      request.onsuccess = () => resolve(request.result);
    });
    db.close();
    const local = Object.entries(localStorage).filter(([key]) => key.startsWith(`webirc:${path}:`));
    return JSON.stringify([saved, local]);
  }, new URL(url).pathname);

declare global {
  interface Window {
    opened?: IDBDatabase[]; // 開いたことのある、端末の保存場所
  }
}
const closeKept = () => {
  for (const db of window.opened ?? []) db.close();
};

test('T99 ログアウトすると、端末に保存した発言が消える', async ({ kuro, room, open }) => {
  const page = await open('pc', { storageState: undefined });
  await page.addInitScript(() => {
    const { open } = IDBFactory.prototype;
    IDBFactory.prototype.open = function (...args) {
      const request = open.apply(this, args);
      request.addEventListener('success', () => {
        window.opened = [...(window.opened ?? []), request.result];
      });
      return request;
    };
  });
  // 一度でも出た画面を覚えておく
  await page.addInitScript(() => {
    new MutationObserver(() => {
      const seen = document.documentElement.dataset;
      if (document.querySelector('.list')) seen.list = 'yes';
      if (document.body?.textContent?.includes('読み込んでいます')) seen.waiting = 'yes';
    }).observe(document, { childList: true, subtree: true });
  });
  await page.goto(site);
  await expect(page.getByLabel('パスワード')).toBeVisible();
  // ログインしているかがわかるまで、使えない一覧を見せない
  expect(await page.evaluate(() => ({ ...document.documentElement.dataset }))).toEqual({ waiting: 'yes' });
  await page.getByLabel('パスワード').fill('まちがい');
  await page.getByRole('button', { name: 'ログイン' }).click();
  await expect(page.locator('.notice')).toHaveText('パスワードが違います');
  await page.getByLabel('パスワード').fill(password);
  await page.getByRole('button', { name: 'ログイン' }).click();
  await page.locator('.row', { hasText: room.name }).click();
  kuro.say(room.name, '秘密の話');
  await expect(said(page, '秘密の話')).toBeVisible();
  await page.locator('.compose textarea').fill('書きかけの秘密');
  await expect.poll(() => kept(page.context(), site)).toContain('秘密の話');
  expect(await kept(page.context(), site)).toContain('書きかけの秘密');
  // iOS は、アプリが裏に回っている間に、保存する場所を閉じることがある。開き直して、保存を続ける
  await page.evaluate(closeKept);
  kuro.say(room.name, '閉じられた後の話');
  await expect.poll(() => kept(page.context(), site)).toContain('閉じられた後の話');
  await page.evaluate(closeKept);

  await page.goto(`${site}#/settings`);
  await page.getByRole('button', { name: 'この端末からログアウト' }).click();
  await page.waitForURL(site); // 画面に残っている分も消すために、アプリが自分で開き直す
  await expect(page.getByLabel('パスワード')).toBeVisible();
  await expect.poll(() => kept(page.context(), site)).toBe('[[],[]]');
  // 開き直しても、ログインの画面になる
  await page.reload();
  await expect(page.getByLabel('パスワード')).toBeVisible();
  await expect(page.locator('.row')).toHaveCount(0);
});

test('T117 設定のいちばん下に、動いている版が出る', async ({ phone }) => {
  const running = compose(['exec', '-T', 'webirc', '/webirc', 'version']).trim();
  await phone.goto(`${site}#/settings`);
  await expect(phone.getByText(`webirc ${running}`, { exact: true })).toBeVisible();
});

test('T104 同じドメインの 2 つは、別々にログインでき、互いに影響しない', async ({ open }) => {
  const one = await open('pc');
  await one.goto(site);
  await expect(one.locator('.foot b')).toHaveText('Taro');
  const two = await one.context().newPage();
  await two.goto(otherSite);
  await expect(two.getByLabel('パスワード')).toBeVisible();
  await two.getByLabel('パスワード').fill(password);
  await two.getByRole('button', { name: 'ログイン' }).click();
  await expect(two.locator('.foot b')).toHaveText('Jiro');
  await expect.poll(() => kept(two.context(), otherSite)).toContain('Jiro');
  await two.goto(`${otherSite}#/settings`);
  await two.getByRole('button', { name: 'この端末からログアウト' }).click();
  await expect(two.getByLabel('パスワード')).toBeVisible();
  await one.reload();
  await expect(one.locator('.foot b')).toHaveText('Taro');
  await expect.poll(() => kept(one.context(), site)).toContain('Taro');
});

test('T104 どちらも、アプリとしてインストールできる', async () => {
  // Chrome 自身の判定は、証明書の要らない localhost で調べる
  const gates = ['webirc', 'webirc2'].map((host) =>
    net.createServer((c) => {
      const s = net.connect(8080, host);
      c.on('error', () => {}).pipe(s);
      s.on('error', () => {}).pipe(c);
    }),
  );
  const context = await chromium.launchPersistentContext('', { channel: 'chromium' });
  const ids = [];
  for (const [i, path] of ['/webirc/', '/webirc2/'].entries()) {
    const gate = gates[i] as net.Server;
    await new Promise<void>((resolve) => gate.listen(0, '127.0.0.1', resolve));
    const page = await context.newPage();
    await page.goto(`http://localhost:${(gate.address() as net.AddressInfo).port}${path}`);
    await page.evaluate(() => navigator.serviceWorker.ready);
    const cdp = await context.newCDPSession(page);
    const { errors, data } = await cdp.send('Page.getAppManifest');
    expect(errors).toEqual([]);
    expect((await cdp.send('Page.getInstallabilityErrors')).installabilityErrors).toEqual([]);
    ids.push(JSON.parse(data as string).id);
  }
  expect(ids).toEqual(['/webirc/', '/webirc2/']);
  await context.close();
  for (const gate of gates) gate.close();
});
