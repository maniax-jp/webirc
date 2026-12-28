// 会話をまたぐ操作。ほかのテストの会話にも触るので、1 つずつ動かす
import { arrived, expect, openRoom, said, site, test, unique } from '../../lib/site.ts';

test('T71 PC では、キーで会話を移り、直前の発言を書き直せる', async ({ kuro, api, pc }) => {
  await api.call('POST', 'read-all', { id: 2 ** 40 }); // ほかのテストの会話が、混ざらないようにする
  const names = [unique('#k1'), unique('#k2'), unique('#k3')] as const;
  const ids: number[] = [];
  for (const name of names) {
    await kuro.join(name);
    ids.push(await api.join(name));
    kuro.say(name, `${name} の発言`);
    await arrived(api, { id: ids.at(-1) as number }, `${name} の発言`);
  }
  const [a, b, c] = ids as [number, number, number];
  await api.read(c);
  const title = pc.locator('.title h1');
  await openRoom(pc, { id: c });
  await expect(title).toHaveText(names[2]);
  // 未読のあるものが新しい順に 2 つ並び、次に、読み終えた 3 つ目が続く
  const order = () => pc.locator('.row .t').allTextContents();
  await expect.poll(async () => (await order()).slice(0, 3)).toEqual([names[1], names[0], names[2]]);

  // Alt を押している間は、読んでも並びが変わらないので、順にたどれる
  await pc.keyboard.down('Alt');
  for (const [key, want] of [
    ['ArrowUp', names[0]],
    ['ArrowUp', names[1]],
    ['ArrowDown', names[0]],
    ['ArrowDown', names[2]],
  ] as const) {
    await pc.keyboard.press(key);
    await expect(title).toHaveText(want);
    await expect(pc.locator('.row', { hasText: want }).locator('.badge')).toHaveCount(0); // 読んだ
  }
  expect((await order()).slice(0, 3)).toEqual([names[1], names[0], names[2]]);
  await pc.keyboard.up('Alt');

  // Alt+Shift では、未読のあるものだけをたどる。端まで行ったら、反対の端に移る
  kuro.say(names[1], '新しい発言');
  await expect(pc.locator('.row', { hasText: names[1] }).locator('.badge')).toHaveText('1');
  await pc.keyboard.press('Alt+Shift+ArrowDown');
  await expect(title).toHaveText(names[1]);

  await openRoom(pc, { id: a });
  const field = pc.locator('.compose textarea');
  await expect(field).toBeFocused();
  await pc.keyboard.type('書き間違い');
  await pc.keyboard.press('Enter');
  await expect(said(pc, '書き間違い')).toBeVisible();
  await pc.locator('.log').click(); // 発言の欄を押しても、続けて打てる
  await pc.keyboard.type('x');
  await expect(field).toHaveValue('x');
  await pc.keyboard.press('Backspace');
  await pc.keyboard.press('ArrowUp');
  await expect(field).toHaveValue('書き間違い');
  // 開き直した後も、読み込んである発言から探す。NOTICE は、自動で投稿したタイトルかもしれないので飛ばす
  await field.fill(`/notice ${names[0]} タイトル`);
  await pc.keyboard.press('Enter');
  await expect(said(pc, 'タイトル')).toBeVisible();
  await field.fill('');
  await pc.reload();
  await expect(said(pc, 'タイトル')).toBeVisible();
  await expect(field).toBeFocused();
  await pc.keyboard.press('ArrowUp');
  await expect(field).toHaveValue('書き間違い');
  await field.fill('');
  for (const id of [a, b, c]) await api.call('DELETE', `conversations/${id}`);
});

// キーワードを大量に流すので、ほかのテストと同時には動かさない
test('T58 一覧の途中から発言を開いて戻ると、同じところに戻る。開き直すと、いちばん上から出る', async ({
  kuro,
  room,
  api,
  phone,
}) => {
  const mark = unique('印');
  const lines = Array.from({ length: 60 }, (_, i) => `たろう、${mark} の ${i + 1} 番`);
  await kuro.flood(room.name, lines);
  await arrived(api, room, lines[59] as string);
  await phone.goto(site);
  await phone.getByRole('link', { name: 'キーワード' }).tap();
  // 続きを読み込みながら、下へたどる
  const item = phone.locator('.result', { hasText: `${mark} の 5 番` });
  await expect(async () => {
    await phone.locator('.result').last().scrollIntoViewIfNeeded();
    expect(await item.count()).toBe(1);
  }).toPass();
  await item.scrollIntoViewIfNeeded();
  const { y } = (await item.boundingBox()) as { y: number };
  await item.tap();
  await expect(phone.locator('.m.found')).toContainText(`${mark} の 5 番`);
  // 読んでいる間に新しいものが上に加わっても、位置は動かない
  kuro.say(room.name, `たろう、${mark} の新しい話`);
  await arrived(api, room, `たろう、${mark} の新しい話`);
  await phone.goBack();
  await expect(phone.locator('.result', { hasText: `${mark} の新しい話` })).toBeAttached();
  await expect.poll(async () => Math.abs(((await item.boundingBox())?.y ?? 0) - y)).toBeLessThan(2);

  await phone.getByRole('button', { name: '戻る' }).tap();
  await phone.getByRole('link', { name: 'キーワード' }).tap();
  await expect(phone.locator('.result').first()).toBeInViewport();
});

test('T58 未読をまとめて読む途中で会話を開いて戻ると、次の会話の見出しから続きを読める', async ({
  kuro,
  api,
  phone,
}) => {
  await api.call('POST', 'read-all', { id: 2 ** 40 });
  const ids = new Map<string, number>();
  for (const name of [unique('#a'), unique('#b'), unique('#c')]) {
    await kuro.join(name);
    ids.set(name, await api.join(name));
    await kuro.flood(
      name,
      Array.from({ length: 40 }, (_, i) => `${name} の ${i + 1}`),
    );
    await arrived(api, { id: ids.get(name) as number }, `${name} の 40`);
  }
  await phone.goto(`${site}#/unread`);
  const names = phone.locator('.unread h2 .from');
  await expect(names).toHaveCount(3);
  const [first, second, third] = await names.allTextContents();
  // 2 つ目の会話を読んでいる途中で、それを開く
  await phone.locator('.unread section', { hasText: second }).evaluate((s) => s.scrollIntoView());
  await phone.locator('.unread .m', { hasText: `${second} の 9` }).tap();
  await expect(phone.locator('.title h1')).toHaveText(second as string);
  await api.read(ids.get(second as string) as number);
  await phone.goBack();
  await expect(names).toHaveText([first as string, third as string]);
  const top = await phone.locator('.unread').evaluate((e) => e.getBoundingClientRect().top);
  const heading = phone.locator('.unread h2', { hasText: third });
  await expect.poll(async () => Math.abs(((await heading.boundingBox())?.y ?? 0) - top)).toBeLessThan(2);
  await expect(phone.locator('.unread .m p').getByText(`${third} の 1`, { exact: true })).toBeInViewport();
  for (const id of ids.values()) await api.call('DELETE', `conversations/${id}`);
});

test('T59 「すべて既読にする」と、ほかの端末の未読も消える。まだ見ていない発言は残る', async ({
  kuro,
  room,
  api,
  phone,
  pc,
}) => {
  await api.call('POST', 'read-all', { id: 2 ** 40 });
  const other = unique('#t');
  const id = await api.join(other);
  await kuro.join(other);
  kuro.say(room.name, '未読 1', '未読 2');
  kuro.say(other, 'たろう、未読 3');
  await arrived(api, { id }, 'たろう、未読 3');
  // PC は、既読にならないように、会話ではない画面を開いておく
  await pc.goto(`${site}#/settings`);
  const badge = (name: string) => pc.locator('.row', { hasText: name }).locator('.badge');
  await expect(badge(room.name)).toHaveText('2');
  await expect(badge(other)).toHaveText('1');
  await phone.goto(`${site}#/unread`);
  const messages = phone.locator('.unread .m p');
  await expect(messages).toHaveCount(3);

  // 開いた後に届いた発言は、押しても既読にならず、続けて表示される
  kuro.say(room.name, '後から届いた');
  await expect(phone.getByRole('button', { name: '後から届いた発言を読み込む' })).toBeVisible();
  await expect(messages).toHaveCount(3);
  const readAll = phone.getByRole('button', { name: 'すべて既読にする' });
  await readAll.tap();
  await expect(messages).toHaveText(['後から届いた']);
  await expect(badge(room.name)).toHaveText('1');
  await expect(badge(other)).toHaveCount(0);
  await readAll.tap();
  await expect(phone.locator('.empty')).toHaveText('未読はありません');
  await expect(pc.locator('.list .badge')).toHaveCount(0);
  await api.call('DELETE', `conversations/${id}`);
});
