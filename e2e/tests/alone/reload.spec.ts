// 動いたまま、設定ファイルの変更を反映する
import fs from 'node:fs';
import { docker, expect, openRoom, type Room, said, test, unique } from '../../lib/site.ts';

const folder = 'run/one/config';
const file = `${folder}/config.yaml`;
const container = 'webirc-e2e-webirc-1';

/** Ansible と同じように、別の名前で書いたものと置き換えてから、読み直させる */
function apply(text: string): void {
  fs.writeFileSync(`${folder}/new.yaml`, text);
  fs.renameSync(`${folder}/new.yaml`, file);
  docker('kill -s HUP', 'webirc');
}

test('T100 足したチャンネルに入り、変えたネットワークだけがつなぎ直す', async ({
  kuro,
  room,
  api,
  pc,
  phone,
}) => {
  const original = fs.readFileSync(file, 'utf8');
  const added = unique('#add');
  await kuro.join(added);
  await openRoom(pc, room);
  await phone.goto('https://web/webirc/');
  await phone.locator('.row', { hasText: room.name }).waitFor();
  await pc.locator('.compose textarea').pressSequentially('書いている途中');
  try {
    const changed = original
      .replace('kagi"]', `kagi", "${added}"]`)
      .replace('nick: "Taro2"', 'nick: "Taro3"');
    apply(changed);
    await kuro.wait(new RegExp(`^:Taro!\\S+ JOIN :?${added}$`));
    for (const page of [pc, phone]) await expect(page.locator('.row', { hasText: added })).toBeVisible();
    await expect(async () => {
      kuro.send('WHOIS Taro3', 'WHOIS Taro2');
      await kuro.wait(/ 311 \S+ Taro3 /, 500);
      await kuro.wait(/ 401 \S+ taro2 /i, 500); // ngIRCd は小文字にして返す
    }).toPass({ timeout: 15_000 });
    expect(kuro.lines.filter((l) => / (QUIT|PART) /.test(l))).toEqual([]); // main はつながったまま
    // 開いたままの画面は、そのまま使える
    await expect(pc.locator('.compose textarea')).toHaveValue('書いている途中');
    kuro.say(room.name, '読み直した後');
    await expect(said(pc, '読み直した後')).toBeVisible();
    await pc.keyboard.press('Enter');
    await expect.poll(() => kuro.heard(room.name)).toEqual(['書いている途中']);
  } finally {
    apply(original);
    await expect(async () => {
      kuro.send('WHOIS Taro2');
      await kuro.wait(/ 311 \S+ Taro2 /, 500);
    }).toPass({ timeout: 15_000 });
    // 設定から消しただけでは、入ったままになる
    const { conversations } = await api.call<{ conversations: Room[] }>('GET', 'conversations');
    await api.call('DELETE', `conversations/${conversations.find((c) => c.name === added)?.id}`);
  }
});

test('T101 間違いのある設定では、前の設定で動き続け、間違いの場所が画面と記録に出る', async ({
  kuro,
  room,
  pc,
  open,
}) => {
  const original = fs.readFileSync(file, 'utf8');
  const line = original.split('\n').findIndex((l) => l.includes('encoding:')) + 1;
  const problem = `${line} 行目: 使えない文字コードです: sjis`;
  await openRoom(pc, room);
  try {
    apply(original.replace('iso-2022-jp', 'sjis'));
    const notice = pc.locator('.notices .notice');
    await expect(notice).toContainText('設定を読み直せません。前の設定で動き続けます');
    await expect(notice).toContainText(problem);
    expect(docker('logs --since 1m', 'webirc')).toContain(problem);
    await notice.getByRole('button', { name: '閉じる' }).click();
    await expect(notice).toHaveCount(0);
    kuro.say(room.name, '前の設定のまま');
    await expect(said(pc, '前の設定のまま')).toBeVisible();
    expect(kuro.lines.filter((l) => l.includes(' QUIT '))).toEqual([]);
    docker(`exec ${container} /webirc healthcheck`); // 設定ファイルに間違いがあっても、動作は正常
    // 誰も見ていないときの間違いは、次に開いた画面に出す
    await pc.goto('about:blank');
    await pc.waitForTimeout(500);
    docker('kill -s HUP', 'webirc');
    await pc.waitForTimeout(500);
    const later = await open('phone');
    await openRoom(later, room);
    await expect(later.locator('.notices .notice')).toContainText(problem);
  } finally {
    apply(original);
  }
});
