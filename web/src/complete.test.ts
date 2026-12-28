import { describe, expect, it, vi } from 'vitest';

vi.mock('./store', () => ({})); // ここでは、文字の処理だけを確かめる
const { filled, findCandidates } = await import('./complete');

describe('T61: nick の補完', () => {
  const names = ['hazuki', 'Hayato', 'kuro', '[bot]', 'たろう'];
  it.each([
    ['ha', 0, ['hazuki', 'Hayato']],
    ['HAY', 0, ['Hayato']],
    ['おはよう ha', 5, ['hazuki', 'Hayato']],
    ['おはようha', 4, ['hazuki', 'Hayato']], // 日本語に続けて書いても見つける
    ['(ku', 1, ['kuro']],
    ['1 行目\nku', 5, ['kuro']],
    ['/msg ku', 5, ['kuro']],
    ['[b', 0, ['[bot]']],
    ['それはた', 3, ['たろう']],
  ])('「%s」', (text, start, found) => {
    expect(findCandidates(text, text.length, names)).toEqual({ start, found });
  });
  it.each(['', 'ha ', 'xha', 'aloha', 'https://example.com/ku', 'z'])('「%s」では出さない', (text) => {
    expect(findCandidates(text, text.length, names)).toBeNull();
  });
  it('文の途中では、その位置より前だけを見る', () => {
    expect(findCandidates('ku です', 2, names)).toEqual({ start: 0, found: ['kuro'] });
    expect(findCandidates('kuro です', 2, names)).toEqual({ start: 0, found: ['kuro'] });
  });
  it('行の先頭なら「: 」、途中なら空白を付ける', () => {
    expect(filled('ku', 0, 2, 'kuro')).toBe('kuro: ');
    expect(filled('a\nku', 2, 4, 'kuro')).toBe('kuro: ');
    expect(filled('a ku', 2, 4, 'kuro')).toBe('kuro ');
    expect(filled('a ku です', 2, 4, 'kuro')).toBe('kuro');
  });
});
