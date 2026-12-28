// 送る: 入力欄の操作
import { expect, openRoom, test, texts } from '../../lib/site.ts';

test('T70 PC は Enter で送信し、Shift+Enter で改行する', async ({ kuro, room, pc }) => {
  await openRoom(pc, room);
  const field = pc.locator('.compose .field');
  await expect(field).toBeFocused();
  await pc.keyboard.type('1 行目');
  await pc.keyboard.press('Shift+Enter');
  await pc.keyboard.type('2 行目');
  await expect(field).toHaveValue('1 行目\n2 行目');
  await pc.keyboard.press('Enter');
  await expect(field).toHaveValue('');
  await kuro.wait(/ :2 行目$/);
  expect(kuro.heard(room.name)).toEqual(['1 行目', '2 行目']);
  await expect.poll(() => texts(pc)).toEqual(['1 行目', '2 行目']);
  await expect(pc.locator('.pending')).toHaveCount(0);
});

test('T70 変換を確定する Enter では送信しない', async ({ kuro, room, pc }) => {
  await openRoom(pc, room);
  const field = pc.locator('.compose .field');
  await expect(field).toBeFocused();
  // Windows と Mac の Chrome: 変換中の Enter が、isComposing の付いた形で届く
  const cdp = await pc.context().newCDPSession(pc);
  await cdp.send('Input.imeSetComposition', { text: 'かんじ', selectionStart: 3, selectionEnd: 3 });
  const enter = { key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 229 };
  await cdp.send('Input.dispatchKeyEvent', { type: 'rawKeyDown', ...enter });
  await cdp.send('Input.insertText', { text: '漢字' });
  await cdp.send('Input.dispatchKeyEvent', { type: 'keyUp', ...enter });
  await expect(field).toHaveValue('漢字');
  // Mac の Safari: 確定した後に、keyCode が 229 の Enter が届く
  await field.dispatchEvent('keydown', { key: 'Enter', keyCode: 229, bubbles: true, cancelable: true });
  await expect(field).toHaveValue('漢字');
  // 変換が終わった後の Enter では、送信する
  await pc.keyboard.press('Enter');
  await kuro.wait(/ :漢字$/);
  expect(kuro.heard(room.name)).toEqual(['漢字']);
});

test('T70 iPhone は改行キーで改行し、ボタンで送信する', async ({ kuro, room, phone }) => {
  await openRoom(phone, room);
  const field = phone.locator('.compose .field');
  await field.tap();
  await phone.keyboard.type('1 行目');
  await phone.keyboard.press('Enter');
  await phone.keyboard.type('2 行目');
  await expect(field).toHaveValue('1 行目\n2 行目');
  await phone.getByRole('button', { name: '送信' }).tap();
  await kuro.wait(/ :2 行目$/);
  expect(kuro.heard(room.name)).toEqual(['1 行目', '2 行目']);
  // 続けて書けるように、キーボードを閉じない
  await expect(field).toBeFocused();
});
