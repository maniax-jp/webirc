// オペ権限の自動処理を、本物の IRC サーバで確かめる
import type { Irc } from '../../lib/irc.ts';
import { Api, arrived, expect, password, test, unique } from '../../lib/site.ts';

/** チャンネルのモードを、付けた順によらずに比べられる形で返す */
async function modes(irc: Irc, channel: string): Promise<string> {
  irc.lines.length = 0;
  irc.send(`MODE ${channel}`);
  const [flags = '', ...values] = (await irc.wait(/ 324 /)).split(' ').slice(4);
  return [[...flags].sort().join(''), ...values.sort()].join(' ');
}

/** 禁止(b)、例外(e)、招待(I)のリストに入っているもの */
async function masks(irc: Irc, channel: string, mode: 'b' | 'e' | 'I'): Promise<string[]> {
  const [item, end] = { b: [367, 368], e: [348, 349], I: [346, 347] }[mode] as [number, number];
  irc.lines.length = 0;
  irc.send(`MODE ${channel} +${mode}`);
  await irc.wait(new RegExp(` ${end} `));
  return irc.lines
    .filter((l) => l.includes(` ${item} `))
    .map((l) => l.split(' ')[4] as string)
    .sort();
}

test('T26 自分が作ったチャンネルにだけ、モードを付ける', async ({ api, kuro, playwright }) => {
  const [created, existing] = [unique('#new'), unique('#old')];
  await kuro.join(existing);
  await api.join(existing);
  await api.join(created);
  await kuro.join(created);
  await expect.poll(() => modes(kuro, created)).toBe('+ns');
  expect(await modes(kuro, existing)).toBe('+');

  // 設定を空にした webirc では、付けない
  const request = await playwright.request.newContext({ ignoreHTTPSErrors: true });
  const second = new Api(request, 'https://web/webirc2/');
  await second.call('POST', 'login', { password });
  const plain = unique('#plain');
  await second.join(plain);
  await kuro.join(plain);
  expect(await modes(kuro, plain)).toBe('+');
  await request.dispose();
});

test('T29 権限のないまま一人になると、入り直して取り戻し、元の状態に戻す', async ({ api, kuro }) => {
  const name = unique('#lost');
  await kuro.join(name);
  kuro.send(
    `MODE ${name} +ntk aikotoba`,
    `MODE ${name} +l 30`,
    `MODE ${name} +bb iyana!*@* *!*@bad.example`,
    `MODE ${name} +e yoi!*@*`,
    `MODE ${name} +I maneita!*@*`,
    `TOPIC ${name} :前からの話題`,
  );
  await kuro.wait(new RegExp(` TOPIC ${name} `));
  const before = [await modes(kuro, name), await masks(kuro, name, 'b')];
  expect(before).toEqual(['+klnt 30 aikotoba', ['*!*@bad.example', 'iyana!*@*']]);
  const path = { network: 'main', name, key: 'aikotoba' };
  const { id } = await api.call<{ id: number }>('POST', 'join', path);
  kuro.send(`PART ${name}`);
  await arrived(api, { id }, '前からの話題'); // トピックを最後に戻す

  // 戻ってみると、前と同じ状態で、webirc に権限がある
  kuro.lines.length = 0;
  await kuro.join(name, 'aikotoba');
  expect(await kuro.wait(/ 353 /)).toContain('@Taro');
  expect(await kuro.wait(/ 332 /)).toMatch(/ :前からの話題$/);
  expect([await modes(kuro, name), await masks(kuro, name, 'b')]).toEqual(before);
  expect(await masks(kuro, name, 'e')).toEqual(['yoi!*@*']);
  expect(await masks(kuro, name, 'I')).toEqual(['maneita!*@*']);
});
