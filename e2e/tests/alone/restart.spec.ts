// webirc を止めたり、作り直したりする
import { docker, expect, openRoom, recreate, said, site, test } from '../../lib/site.ts';

test('T41 発言の直後に強制終了しても、直前の発言まで残っている', async ({ kuro, room, pc }) => {
  await openRoom(pc, room);
  kuro.say(room.name, ...Array.from({ length: 50 }, (_, i) => `直前 ${i + 1}`));
  await said(pc, '直前 50').waitFor();
  docker('kill', 'webirc');
  docker('start', 'webirc');
  const again = await pc.context().newPage();
  await expect(async () => {
    await openRoom(again, room);
    await expect(said(again, '直前 50')).toBeVisible();
  }).toPass({ timeout: 20_000 });
});

test('T93 コンテナを作り直しても、ログインが続く', async ({ room, kuro, phone }) => {
  await openRoom(phone, room);
  recreate('webirc');
  // 開いたままの画面は、つなぎ直して、また届くようになる
  await kuro.wait(new RegExp(` JOIN :?${room.name}$`), 20_000);
  kuro.say(room.name, '作り直した後');
  await expect(said(phone, '作り直した後')).toBeVisible({ timeout: 15_000 });
  // 開き直しても、ログインの画面にならない
  const again = await phone.context().newPage();
  await again.goto(site);
  await expect(again.locator('.row', { hasText: room.name })).toBeVisible();
});
