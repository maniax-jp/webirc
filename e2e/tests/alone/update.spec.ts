// 新しい版への入れ替わり
import fs from 'node:fs';
import { docker, expect, openRoom, test } from '../../lib/site.ts';

const config = 'run/one/config/config.yaml';

test('T80 新しい版になると自動で読み込み直す。入力中なら、終わるまで待つ', async ({ room, phone, pc }) => {
  const original = fs.readFileSync(config, 'utf8');
  await Promise.all([openRoom(phone, room), openRoom(pc, room)]);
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
    await pc.keyboard.press('Enter');
    await expect(pc).toHaveTitle('新しい webirc');
  } finally {
    fs.writeFileSync(config, original);
    docker('restart -t 2', 'webirc');
    await expect(phone).toHaveTitle('webirc', { timeout: 20_000 });
  }
});
