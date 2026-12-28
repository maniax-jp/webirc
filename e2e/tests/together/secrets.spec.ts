// 秘密情報と発言が、出てはいけないところに出ないこと
import { spawnSync } from 'node:child_process';
import { createECDH, randomBytes } from 'node:crypto';
import fs from 'node:fs';
import { DatabaseSync } from 'node:sqlite';
import { Api, expect, password, site, test, unique } from '../../lib/site.ts';

/** コンテナが動き始めてからの記録。標準エラーに出たものも含める */
function records(service: string): string {
  const args = ['logs', `webirc-e2e-${service}-1`];
  const { stdout, stderr } = spawnSync('docker', args, { encoding: 'utf8', maxBuffer: 1 << 28 });
  return stdout + stderr;
}

/** データベースから、文字の列を 1 つ読む */
function column(folder: 'one' | 'two', sql: string): string[] {
  const db = new DatabaseSync(`run/${folder}/data/webirc.db`, { readOnly: true });
  try {
    return db
      .prepare(sql)
      .all()
      .map((row) => String(Object.values(row)[0]));
  } finally {
    db.close();
  }
}

/** 記録では引用符などの書き方が変わるので、変わらない部分のうち、いちばん長いところを探す */
const longest = (text: string) => text.split(/[\p{Cc}"\\]+/u).reduce((a, b) => (b.length > a.length ? b : a));

test('T103、T107 秘密情報は、画面にも API にも記録にも出ない。発言は、記録に出ない', async ({
  kuro,
  open,
}) => {
  const wrong = unique('machigai'); // 打ち間違い。ほかのサイトのパスワードかもしれない
  const key = unique('himitsu');
  const endpoint = `https://web/${unique('okurisaki')}`;
  const auth = randomBytes(16).toString('base64url');
  const locked = unique('#key');
  await kuro.join(locked);
  kuro.send(`MODE ${locked} +k ${key}`, `TOPIC ${locked} :記録に残らない話題`);
  await kuro.wait(new RegExp(` TOPIC ${locked} `));

  // ひととおり操作する
  const pc = await open('pc', { storageState: undefined });
  await pc.goto(site);
  const login = async (typed: string) => {
    await pc.getByLabel('パスワード').fill(typed);
    await pc.getByRole('button', { name: 'ログイン' }).click();
  };
  await login(wrong);
  await expect(pc.locator('.notice')).toHaveText('パスワードが違います');
  await login(password);
  await pc.locator('.row').first().waitFor();
  await pc.evaluate(() => {
    const kept = window as unknown as { received: string };
    kept.received = '';
    void fetch('api/events').then(async (r) => {
      const stream = (r.body as ReadableStream<BufferSource>).pipeThrough(new TextDecoderStream());
      for await (const text of stream as unknown as AsyncIterable<string>) kept.received += text;
    });
  });
  const mine = new Api(pc.context().request);
  const curve = createECDH('prime256v1');
  await mine.call('PUT', 'push/subscription', {
    endpoint,
    url: site,
    keys: { p256dh: curve.generateKeys('base64url'), auth },
  });
  const refused = String(await mine.call('POST', 'push/test').catch((e) => e));
  expect(refused).toContain('通知を送れませんでした');

  await pc.goto(`${site}#/join`);
  await pc.getByLabel('チャンネル名').fill(locked);
  await pc.getByLabel(/^キー/).fill(key);
  await pc.getByRole('button', { name: '参加する' }).click();
  await expect(pc.locator('.title h1')).toHaveText(locked);
  const id = /#\/c\/(\d+)/.exec(pc.url())?.[1] as string;
  await pc.locator('.compose textarea').fill('記録に残らない発言');
  await pc.keyboard.press('Enter');
  await expect.poll(() => kuro.heard(locked)).toEqual(['記録に残らない発言']);
  kuro.say(locked, 'たろう、記録に残らない返事 https://example.com/?token=1234');
  await expect(pc.locator('.log')).toContainText('記録に残らない返事');
  kuro.say('Taro', '記録に残らない 1 対 1 の話');
  await expect(pc.locator('.row .name', { hasText: kuro.nick })).toBeVisible();

  const screens: string[] = [];
  for (const path of [
    ...['', 'keywords', 'unread', 'topics', 'search', 'settings', 'join'],
    ...[`c/${id}`, `c/${id}/info`],
  ]) {
    await pc.goto(`${site}#/${path}`);
    await pc.waitForTimeout(300);
    screens.push(await pc.content());
  }
  const answers: unknown[] = [];
  for (const path of [
    ...[
      'conversations',
      `conversations/${id}`,
      `conversations/${id}/messages`,
      `conversations/${id}/members`,
    ],
    ...['keywords', 'unread', 'search?q=記録に残らない', 'settings', 'sessions', 'push/key'],
  ])
    answers.push(await mine.call('GET', path));
  const received = await pc.evaluate(() => (window as unknown as { received: string }).received);
  for (const sign of ['event: state', '記録に残らない返事']) expect(received).toContain(sign);
  const log = records('webirc') + records('webirc2');

  const secrets = {
    ログイン用のパスワード: password,
    打ち間違えたパスワード: wrong,
    パスワードのハッシュ: /argon2id:[^"]+/.exec(fs.readFileSync('run/one/config/config.yaml', 'utf8'))?.[0],
    ログイン中の端末の鍵: (await pc.context().cookies())[0]?.value,
    サーバパスワード: process.env.IRC_PASSWORD,
    設定ファイルに書いたキー: 'himitsu-no-kagi',
    画面で打ったキー: key,
    通知の送り先: endpoint,
    通知の暗号の鍵: auth,
    通知の署名の鍵: column('one', "SELECT value FROM settings WHERE name = 'push_key'")[0]?.slice(1, -1),
  };
  const places = {
    画面: screens.join('\n'),
    API: JSON.stringify(answers) + refused,
    更新の配信: received,
    記録: log,
  };
  const leaks: string[] = [];
  for (const [what, secret = ''] of Object.entries(secrets)) {
    expect(secret.length, what).toBeGreaterThan(8);
    for (const [where, text] of Object.entries(places))
      if (text.includes(secret)) leaks.push(`${where}: ${what}`);
  }
  expect(leaks).toEqual([]);

  // 記録には、接続と誤りはあるが、発言とトピックはない。同時に動いているほかのテストの分も調べる
  for (const sign of ['msg=起動した', 'msg=接続した', 'msg=ログイン ', 'msg=ログインに失敗'])
    expect(log).toContain(sign);
  const speech = 'SELECT DISTINCT body FROM messages WHERE kind IN (1, 2, 3, 9)'; // 発言、NOTICE、/me、トピック
  const bodies = [...column('one', speech), ...column('two', speech)].map(longest);
  expect(bodies).toContain('記録に残らない発言');
  expect(bodies.filter((b) => b.length > 5 && log.includes(b))).toEqual([]);

  const { conversations } = await mine.call<{ conversations: { id: number; name: string }[] }>(
    'GET',
    'conversations',
  );
  for (const c of conversations)
    if ([locked, kuro.nick].includes(c.name)) await mine.call('DELETE', `conversations/${c.id}`);
  await mine.call('POST', 'logout');
});
