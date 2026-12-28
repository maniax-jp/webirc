// URL のタイトルの投稿。外のサイトにはつながず、サーバの内部を指す URL を断ることだけを確かめる
import { docker, expect, test } from '../../lib/site.ts';

test('T36 サーバの内部を指す URL にはつながず、何も投稿しない', async ({ kuro }) => {
  // 2 つめの webirc だけ、タイトルの投稿を使う設定にしてある
  await kuro.join('#雑談');
  const inside = [
    'http://web/webirc/', // 同じ Docker の中にある、ほかのコンテナ
    'https://web/webirc2/healthz',
    'http://127.0.0.1:8080/webirc2/healthz', // webirc 自身
    'http://localhost/',
    'http://169.254.169.254/latest/meta-data/',
  ];
  kuro.lines.length = 0;
  const start = new Date().toISOString();
  for (const url of inside) kuro.say('#雑談', url);
  // URL は発言の一部なので、記録には、ホストの名前だけが出る
  const failures = () =>
    docker(`logs --since ${start}`, 'webirc2')
      .split('\n')
      .flatMap((l) => /msg=タイトルを調べられない (.*)$/.exec(l)?.[1] ?? []);
  await expect.poll(() => failures().length).toBe(inside.length);
  expect(failures().toSorted()).toEqual(
    inside
      .map((url) => `ホスト=${new URL(url).hostname} 理由=`)
      .toSorted()
      .map((line) => expect.stringMatching(new RegExp(`^${line}.*サーバの内部や LAN にはつながない"$`))),
  );
  kuro.send('PING :end');
  await kuro.wait(/ PONG .*end/);
  expect(kuro.lines.filter((l) => / NOTICE #雑談 /.test(l))).toEqual([]);
});
