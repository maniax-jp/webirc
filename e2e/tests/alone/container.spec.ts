// コンテナとしての動き: 止め方、動作確認用の URL、権限
import { DatabaseSync } from 'node:sqlite';
import { docker, expect, site, test } from '../../lib/site.ts';

const container = 'webirc-e2e-webirc-1';

test('T105 止めると、IRC に QUIT を送ってから、正常に終わる', async ({ kuro, room }) => {
  const start = Date.now();
  docker('stop', 'webirc');
  const took = Date.now() - start;
  const exit = docker('inspect -f {{.State.ExitCode}}', 'webirc').trim();
  docker('start', 'webirc');
  expect(took).toBeLessThan(10_000);
  expect(exit).toBe('0');
  await kuro.wait(/^:Taro!\S+ QUIT /);
  await kuro.wait(new RegExp(`^:Taro!\\S+ JOIN :?${room.name}$`), 20_000);
});

test('T106 動作確認用の URL は、データベースに書けないときに 503 を返す', async ({ pc }) => {
  const health = async () => (await pc.request.get(`${site}healthz`, { timeout: 20_000 })).status();
  await expect.poll(health).toBe(200);
  const db = new DatabaseSync('run/one/data/webirc.db');
  db.exec('BEGIN EXCLUSIVE'); // 別のプログラムがつかんでいて、書けない状態
  try {
    expect(await health()).toBe(503);
    expect(() => docker(`exec ${container} /webirc healthcheck`)).toThrow('503');
  } finally {
    db.close();
  }
  expect(await health()).toBe(200);
  docker(`exec ${container} /webirc healthcheck`);
});

test('T108 配布する構成のとおりに、限られた権限で動いている', async () => {
  const [{ HostConfig: limits }] = JSON.parse(docker('inspect', 'webirc'));
  expect(limits).toMatchObject({
    ReadonlyRootfs: true,
    Privileged: false,
    CapDrop: ['ALL'],
    CapAdd: null,
    SecurityOpt: ['no-new-privileges:true'],
    Memory: 256 * 1024 * 1024,
  });
  // 動いているプログラムが、実際に持っている権限
  const status = docker(`run --rm --pid container:${container} nginx:stable-alpine cat /proc/1/status`);
  expect(status).toMatch(/^Name:\s+webirc$/m);
  expect(status).toMatch(/^Uid:\s+[1-9]\d*\s/m);
  expect(status).toMatch(/^CapEff:\s+0+$/m);
  expect(status).toMatch(/^NoNewPrivs:\s+1$/m);
});

test('T108 イメージに、実行ファイルのほかに何も加えていない', async () => {
  const image = docker(`inspect -f {{.Config.Image}} ${container}`).trim();
  const [{ Config: config }] = JSON.parse(docker(`image inspect ${image}`));
  const names = config.Env.map((e: string) => e.split('=')[0]);
  expect(names.sort()).toEqual(['PATH', 'SSL_CERT_FILE']);
  expect(config.StopSignal).toBe('SIGTERM'); // 書いていないと、SIGHUP を送った後の自動再起動が効かない
  const history = docker(`history --no-trunc --format {{.CreatedBy}} ${image}`).trim().split('\n');
  expect(history.filter((line) => /^(COPY|ADD|RUN) /.test(line))).toEqual([
    'COPY /webirc /webirc # buildkit',
  ]);
});
