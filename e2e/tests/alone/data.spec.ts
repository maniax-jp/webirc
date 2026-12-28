// データのフォルダ: 日別のテキストログ、過去ログの取り込み、写し
import fs from 'node:fs';
import {
  compose,
  docker,
  expect,
  hide,
  openRoom,
  otherSite,
  password,
  said,
  site,
  test,
  unique,
} from '../../lib/site.ts';

interface Found {
  messages: { id: number; conv: number; body: string; time: number }[];
  convs: Record<string, { network: string; name: string; kind: string }>;
}

const two = 'run/two/data';

/** 2 つめの webirc を動かし、ログインできるようになるまで待つ */
async function startSecond(call: () => Promise<unknown>): Promise<void> {
  docker('start', 'webirc2');
  await expect(async () => void (await call())).toPass({ timeout: 20_000 });
}

test('T46 日別のログを、データのフォルダに書き出す', async ({ kuro, room }) => {
  kuro.say(room.name, 'ログに残る発言');
  const today = new Date().toLocaleDateString('sv').replaceAll('-', '.');
  const read = () => fs.readFileSync(`run/one/data/log/${room.name}@main/${today}.txt`, 'utf8');
  await expect(async () => expect(read()).toContain('ログに残る発言')).toPass();
  expect(read()).toMatch(
    new RegExp(`^\\d\\d:\\d\\d:\\d\\d <${room.name}@main:${kuro.nick}> ログに残る発言$`, 'm'),
  );
});

test('T48 過去ログを取り込むと、会話の上に続きが出て、入っていないチャンネルの分は検索で見つかる', async ({
  second,
  open,
}) => {
  const old = 'run/old';
  const write = (folder: string, day: string, ...lines: string[]) => {
    fs.mkdirSync(`${old}/${folder}`, { recursive: true });
    fs.writeFileSync(`${old}/${folder}/${day}.txt`, lines.map((l) => `${l}\n`).join(''));
  };
  write('#雑談@main', '2019.12.31', '23:59:59 <#雑談@main:shiro> 去年の発言');
  write(
    '#雑談@main',
    '2020.01.01',
    '00:00:00 <#雑談@main:shiro> 元日の発言',
    '00:00:01 >#雑談@main:Jiro< 返事',
  );
  const word = unique('kako');
  write('#なくなった@main', '2020.01.01', `12:00:00 <#なくなった@main:midori> ${word} の話`);
  const run = () =>
    compose([
      'run',
      '--rm',
      '--no-deps',
      '-v',
      `${process.env.HOST_DIR}/${old}:/import:ro`,
      'webirc2',
      'import',
      '/import',
    ]);

  // 取り込む前から使っている端末。会話の最初まで読み込んだことが、端末に残っている
  const pc = await open('pc');
  await pc.goto(otherSite);
  await pc.getByLabel('パスワード').fill(password);
  await pc.getByRole('button', { name: 'ログイン' }).click();
  await pc.locator('.row', { hasText: '#雑談' }).click();
  await expect(pc.locator('.log')).toBeVisible();
  await hide(pc, true); // 端末に保存させる
  await pc.waitForTimeout(500);
  await pc.goto('about:blank');

  expect(run).toThrow('ほかの webirc が同じデータを使っています'); // 動いている間は取り込まない
  docker('stop', 'webirc2');
  let printed = '';
  try {
    printed = run();
    expect(run()).toBe(printed); // 2 回目も同じ結果になる
  } finally {
    await startSecond(() => second.call('GET', 'settings'));
  }
  expect(printed).toContain('取り込みました: 4 行、会話 2 件(2019-12-31 〜 2020-01-01)');

  await pc.goto(otherSite);
  await pc.locator('.row', { hasText: '#雑談' }).click();
  await expect(said(pc, '去年の発言')).toBeAttached();
  await expect(said(pc, '返事')).toBeAttached();
  await expect(pc.locator('.row', { hasText: '#なくなった' })).toHaveCount(0);
  const { messages, convs } = await second.call<Found>('GET', `search?q=${word}`);
  const [found] = messages as [Found['messages'][0]];
  expect(convs[found.conv]).toMatchObject({ network: 'main', name: '#なくなった', kind: 'channel' });
  await pc.goto(`${otherSite}#/c/${found.conv}/${found.id}`); // 探した結果から開く
  await expect(pc.locator('.m.found p')).toHaveText(`${word} の話`);
  await expect(pc.locator('.m.found')).toBeInViewport();
});

test('T51 動かしたまま作った写しで起動すると、発言と設定がそろっている', async ({
  api,
  second,
  kuro,
  room,
  pc,
}) => {
  await kuro.flood(
    room.name,
    Array.from({ length: 1000 }, (_, i) => `発言 ${i + 1}`),
  );
  await openRoom(pc, room);
  await said(pc, '発言 1000').waitFor();
  const flood = kuro.flood(
    room.name,
    Array.from({ length: 300 }, (_, i) => `書き出している間 ${i + 1}`),
  );
  const printed = docker('exec webirc-e2e-webirc-1 /webirc backup /data/backup.db');
  await flood;
  expect(printed).toMatch(/^写しを作りました: \/data\/backup\.db\(\d+\.\d MB\)$/m);
  expect(fs.statSync('run/one/data/backup.db').mode & 0o777).toBe(0o600);

  const history = async (from: typeof api, size: number) => {
    const { messages } = await from.call<Found>('GET', `conversations/${room.id}/messages?limit=${size}`);
    return messages.map((m) => `${m.id} ${m.time} ${m.body}`);
  };
  const settings = await api.call('GET', 'settings');
  docker('stop', 'webirc2');
  fs.renameSync(`${two}/webirc.db`, `${two}/original.db`);
  try {
    fs.renameSync('run/one/data/backup.db', `${two}/webirc.db`);
    await startSecond(() => second.call('POST', 'login', { password }));
    expect(await second.call('GET', 'settings')).toEqual(settings);
    const copied = await history(second, 500);
    expect(copied.some((m) => m.endsWith(' 発言 1000'))).toBe(true);
    expect(await history(api, 500)).toEqual(
      expect.arrayContaining(copied.slice(-100).filter((m) => m.includes('発言 '))),
    );
  } finally {
    docker('stop', 'webirc2');
    fs.renameSync(`${two}/original.db`, `${two}/webirc.db`);
    await startSecond(() => second.call('POST', 'login', { password }));
  }
  expect((await pc.request.get(`${site}healthz`)).status()).toBe(200);
});
