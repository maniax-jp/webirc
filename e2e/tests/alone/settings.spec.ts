// 設定の画面のうち、ほかの端末にも関わるもの
import { arrived, expect, password, site, test } from '../../lib/site.ts';

test('T95 一覧から別の端末をログアウトさせると、すぐに使えなくなり、更新も届かなくなる', async ({
  kuro,
  room,
  api,
  open,
}) => {
  // 前のテストで使った端末が残っているので、この端末だけにする
  const { sessions, current } = await api.call<{ sessions: { id: number }[]; current: number }>(
    'GET',
    'sessions',
  );
  for (const s of sessions) if (s.id !== current) await api.call('DELETE', `sessions/${s.id}`);

  const login = async (kind: 'phone' | 'pc') => {
    const page = await open(kind, { storageState: undefined });
    await page.goto(`${site}#/c/${room.id}`);
    await page.getByLabel('パスワード').fill(password);
    await page.getByRole('button', { name: 'ログイン' }).click();
    await expect(page.locator('.log')).toBeVisible();
    return page;
  };
  const phone = await login('phone');
  const pc = await login('pc');
  await pc.goto(`${site}#/settings`);
  const devices = pc.locator('.items li', { hasText: 'ログインは' });
  await expect(devices).toHaveCount(3);
  await expect(devices.filter({ hasText: 'この端末' })).toHaveCount(1);
  await expect(devices.filter({ hasText: 'この端末' }).getByRole('button')).toHaveCount(0);
  const lost = devices.filter({ hasText: 'iPhone の Safari' });
  await lost.getByRole('button', { name: 'ログアウトさせる' }).click();

  await expect(lost).toHaveCount(0);
  await expect(devices).toHaveCount(2);
  await phone.waitForURL(site); // 画面に残っている分も消すために、アプリが自分で開き直す
  await expect(phone.getByLabel('パスワード')).toBeVisible();
  kuro.say(room.name, 'ログアウトさせた後の話');
  await arrived(api, room, 'ログアウトさせた後の話');
  await expect(pc.locator('.row', { hasText: room.name }).locator('.badge')).toHaveText('1');
  await expect(phone.getByText('ログアウトさせた後の話')).toHaveCount(0);
  await phone.reload();
  await expect(phone.getByLabel('パスワード')).toBeVisible();
});

test('T57 並び順を変えると、ほかの端末の一覧も同じ順になる', async ({ kuro, room, api, phone, pc }) => {
  kuro.say(room.name, '新しい発言');
  await arrived(api, room, '新しい発言');
  await phone.goto(site);
  const first = phone.locator('.row').first();
  await expect(first).toContainText(room.name);
  await pc.goto(`${site}#/settings`);
  await pc.getByLabel('キーワード').fill('たろう\n書いている途中');
  // ほかの端末で変えたばかりの設定を、古い内容に戻さないように、変えた項目だけを送る
  const sent = pc.waitForRequest((r) => r.method() === 'PATCH' && r.url().endsWith('/settings'));
  await pc.getByLabel('固定の順').check();
  expect((await sent).postDataJSON()).toEqual({ order: 'fixed' });
  await expect(phone.getByRole('button', { name: '固定の順' })).toBeVisible();
  await expect(first).toContainText('#雑談'); // 設定ファイルの最初に書いてあるもの
  await pc.getByLabel('未読・新着順').check();
  await expect(first).toContainText(room.name);
  // キーワードを書いている間に、ほかの端末でキーワードが変わっても、書いた文は残る
  await api.call('PATCH', 'settings', { keywords: ['はなこ'] });
  await phone.goto(`${site}#/settings`);
  await expect(phone.getByLabel('キーワード')).toHaveValue('はなこ');
  await expect(pc.getByLabel('キーワード')).toHaveValue('たろう\n書いている途中');
  const saved = pc.waitForResponse((r) => r.url().endsWith('/settings'));
  await pc.getByRole('button', { name: '保存する' }).click();
  await saved;
  await expect(phone.getByLabel('キーワード')).toHaveValue('たろう\n書いている途中');
  await api.call('PATCH', 'settings', { keywords: ['たろう'] });
  await expect(pc.getByLabel('キーワード')).toHaveValue('たろう');
});

test('接続の状況が出て、サーバからのお知らせを読める', async ({ phone }) => {
  await phone.goto(`${site}#/settings`);
  const main = phone.locator('.items li', { hasText: 'に接続中' }).first();
  await expect(main).toContainText('irc:6667 に接続中 ・ nick は Taro');
  await main.getByRole('link', { name: 'お知らせ' }).tap();
  await expect(phone.locator('.log .m').first()).toBeVisible();
  await expect(phone.locator('.compose')).toHaveCount(0); // 読むだけの画面
});
