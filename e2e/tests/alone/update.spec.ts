// 新しい版への入れ替わり
import fs from 'node:fs';
import type { Page } from '@playwright/test';
import { docker, expect, hide, openRoom, site, test } from '../../lib/site.ts';

const config = 'run/one/config/config.yaml';

/** 新しい部品の受け取りが、最初の 1 回だけ、通信の途切れで失敗したことにする */
const failOnce = (page: Page) =>
  page.addInitScript(() => {
    const { update } = ServiceWorkerRegistration.prototype;
    ServiceWorkerRegistration.prototype.update = async () => {
      ServiceWorkerRegistration.prototype.update = update;
      throw new TypeError('通信の途切れ');
    };
  });

test('T80 新しい版になると自動で読み込み直す。入力中なら、終わるまで待つ', async ({
  room,
  phone,
  pc,
  open,
}) => {
  const original = fs.readFileSync(config, 'utf8');
  await failOnce(phone);
  await Promise.all([openRoom(phone, room), openRoom(pc, room)]);
  // 設定に打った文は、読み込み直すと消えるので、画面が隠れていても待つ
  const form = await open('pc');
  await form.goto(`${site}#/settings`);
  await form.getByLabel('除外語').fill('保存していない語');
  await hide(form, true);
  await Promise.all([phone, pc].map((p) => p.evaluate(() => navigator.serviceWorker?.ready)));
  await expect(pc).toHaveTitle('webirc');
  await pc.locator('.compose textarea').pressSequentially('書いている途中');
  try {
    // 画面の版は、部品とアプリ名から決まる。名前を変えて、版が上がったことにする
    fs.writeFileSync(config, original.replace('app_name: "webirc"', 'app_name: "新しい webirc"'));
    docker('restart -t 2', 'webirc');
    await expect(phone).toHaveTitle('新しい webirc', { timeout: 20_000 });
    await phone.locator('.log').waitFor(); // 同じ会話のまま開く
    // PC は入力中なので、まだ読み込み直さない
    await expect(pc.locator('.list .notice')).toHaveCount(0, { timeout: 10_000 });
    await pc.waitForTimeout(3000);
    await expect(pc).toHaveTitle('webirc');
    await expect(pc.locator('.compose textarea')).toHaveValue('書いている途中');
    await expect(form).toHaveTitle('webirc');
    await expect(form.getByLabel('除外語')).toHaveValue('保存していない語');
    await form.getByRole('link', { name: room.name }).first().click(); // 設定の画面を離れる
    await expect(form).toHaveTitle('新しい webirc');
    await pc.keyboard.press('Enter');
    await expect(pc).toHaveTitle('新しい webirc');
  } finally {
    fs.writeFileSync(config, original);
    docker('restart -t 2', 'webirc');
    await expect(phone).toHaveTitle('webirc', { timeout: 20_000 });
  }
});
