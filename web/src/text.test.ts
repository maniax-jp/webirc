import { describe, expect, it } from 'vitest';
import { findUrls, findWords, nickColor, parseBody, parseFormat, plain } from './format';
import { arrange, isMinor, longTime, shortTime, sortConversations } from './log';
import type { Conversation, Kind, Message } from './types';

const text = (body: string) => parseFormat(body).map((p) => [p.text, p.style]);

describe('T64: 文字の装飾', () => {
  it.each([
    [
      '太字',
      '\x02a\x02b',
      [
        ['a', { bold: true }],
        ['b', { bold: false }],
      ],
    ],
    [
      '閉じ忘れ',
      'a\x1db',
      [
        ['a', {}],
        ['b', { italic: true }],
      ],
    ],
    [
      '重なったもの',
      '\x02a\x1fb\x02c',
      [
        ['a', { bold: true }],
        ['b', { bold: true, underline: true }],
        ['c', { bold: false, underline: true }],
      ],
    ],
    [
      'まとめて解除',
      '\x02\x1e\x11\x16a\x0fb',
      [
        ['a', { bold: true, strike: true, mono: true, reverse: true }],
        ['b', {}],
      ],
    ],
    [
      '色',
      '\x034a\x03b',
      [
        ['a', { fg: 4, bg: undefined }],
        ['b', {}],
      ],
    ],
    [
      '背景の色',
      '\x0304,12a\x033b',
      [
        ['a', { fg: 4, bg: 12 }],
        ['b', { fg: 3, bg: 12 }],
      ],
    ],
    ['色の後の数字', '\x03041日', [['1日', { fg: 4, bg: undefined }]]],
    ['色の後のカンマ', '\x034,a', [[',a', { fg: 4, bg: undefined }]]],
    [
      '使わない色',
      '\x0399,99a\x04ff0000b',
      [
        ['a', {}],
        ['b', {}],
      ],
    ],
    [
      '色を変えても太字は続く',
      '\x02\x034a\x03b',
      [
        ['a', { bold: true, fg: 4, bg: undefined }],
        ['b', { bold: true }],
      ],
    ],
  ])('%s', (_name, body, want) => {
    expect(text(body)).toEqual(want);
  });
  it('制御文字を残さない', () => {
    const all = Array.from({ length: 32 }, (_, i) => String.fromCharCode(i)).join('x');
    expect(plain(all)).toMatch(/^[x\t\n]+$/);
    expect(plain('\x02\x0304大事\x0f な話')).toBe('大事 な話');
  });
});

describe('T65: URL のリンク', () => {
  it.each([
    ['見て https://example.com/a?b=1#c です', 'https://example.com/a?b=1#c', undefined],
    ['https://example.com/。', 'https://example.com/', undefined],
    ['https://example.com/a、次', 'https://example.com/a', undefined],
    ['(https://example.com/a)', 'https://example.com/a', undefined],
    ['https://ja.example.org/wiki/A_(B)', 'https://ja.example.org/wiki/A_(B)', undefined],
    ['https://example.com/aを見て', 'https://example.com/a', undefined],
    ['https://example.com/a.', 'https://example.com/a', undefined],
    ['「http://example.com」', 'http://example.com', undefined],
    ['ttp://example.com/a', 'ttp://example.com/a', 'http://example.com/a'],
    ['ttps://example.com/a', 'ttps://example.com/a', 'https://example.com/a'],
    ['HTTPS://EXAMPLE.COM/A', 'HTTPS://EXAMPLE.COM/A', 'https://EXAMPLE.COM/A'],
  ])('%s', (body, shown, url) => {
    const [link] = findUrls(body);
    expect(link && body.slice(link.start, link.end)).toBe(shown);
    expect(link?.url).toBe(url ?? shown);
  });
  it.each([
    'javascript:alert(1)',
    'javascript://example.com/%0aalert(1)',
    'http://',
    'https:///a',
    'ftp://example.com',
    'data:text/html,x',
  ])('%s はリンクにしない', (body) => {
    expect(findUrls(body)).toEqual([]);
  });
  it('飾りやキーワードと重なっても、文字は変わらない', () => {
    const pieces = parseBody('\x02見て https://example\x02.com/taro と TARO', ['taro']);
    expect(pieces.map((p) => [p.text, !!p.style.bold, p.url, p.mark])).toEqual([
      ['見て ', true, undefined, undefined],
      ['https://example', true, 'https://example.com/taro', undefined],
      ['.com/', false, 'https://example.com/taro', undefined],
      ['taro', false, 'https://example.com/taro', true],
      [' と ', false, undefined, undefined],
      ['TARO', false, undefined, true],
    ]);
  });
});

describe('語に印を付ける', () => {
  it.each([
    ['ハンカクも', ['ﾊﾝｶｸ'], ['ハンカク']],
    ['ﾊﾝｶｸのｶﾞﾁｬ', ['ガチャ', '半'], ['ｶﾞﾁｬ']],
    ['ＡＢＣとabc', ['abc'], ['ＡＢＣ', 'abc']],
    ['㍿の話', ['株式'], ['㍿']],
    ['明日〜明後日', ['日~明'], ['日〜明']],
    ['𠮟る', ['る'], ['る']],
    ['İstanbul の話', ['話'], ['話']],
    ['たろうたろう', ['たろう', ''], ['たろう', 'たろう']],
    ['なし', ['あり'], []],
  ])('%s から %s', (text, words, want) => {
    expect(findWords(text, words).map((r) => text.slice(r.start, r.end))).toEqual(want);
  });
});

it('nick の色は、大文字と小文字で変わらない', () => {
  expect(nickColor('Kuro')).toBe(nickColor('kuro'));
});
it('nick の色が、1 つの色に偏らない', () => {
  const lists = [
    ['kuro', 'hazuki', 'nagi', 'sora', 'rin', 'hiro', 'zun', 'yuki_', 'tanuki', 'koume', 'hayato', 'mani'],
    Array.from({ length: 24 }, (_, i) => `user${i}`),
  ];
  for (const nicks of lists) {
    const counts = Map.groupBy(nicks, nickColor);
    expect([...counts.keys()].sort()).toEqual([1, 2, 3, 4, 5, 6]);
    for (const same of counts.values()) expect(same.length).toBeLessThan(nicks.length / 3);
  }
});

let next = 1;
const at = (clockText: string, day = 28) =>
  new Date(2026, 11, day, Number(clockText.slice(0, 2)), Number(clockText.slice(3))).getTime();
const say = (time: number, nick: string, kind: Kind = 'privmsg', more: Partial<Message> = {}): Message => ({
  id: next++,
  conv: 1,
  time,
  nick,
  kind,
  body: 'x',
  ...more,
});

describe('発言の並べ方', () => {
  const shape = (messages: Message[], unreadAfter: number | null = null) =>
    arrange(messages, unreadAfter).map((i) =>
      i.type === 'message'
        ? i.cont
          ? '続き'
          : '発言'
        : i.type === 'moves'
          ? `出入り${i.messages.length}`
          : i.type,
    );

  it('同じ人の 5 分以内の続きと、続いた入退室をまとめる', () => {
    expect(
      shape([
        say(at('12:00'), 'kuro'),
        say(at('12:05'), 'kuro'),
        say(at('12:11'), 'kuro'),
        say(at('12:11'), 'aoi'),
        say(at('12:12'), 'rin', 'join'),
        say(at('12:12'), 'rin', 'quit'),
        say(at('12:13'), 'aoi'),
        say(at('12:13'), 'aoi', 'topic'),
        say(at('12:13'), 'rin', 'mode'),
        say(at('12:13'), 'aoi', 'action'),
        say(at('12:13'), 'aoi', 'notice'),
      ]),
    ).toEqual(['day', '発言', '続き', '発言', '発言', '出入り2', '発言', '発言', '続き', '発言', '続き']);
  });
  it('T121: ほかの人の入退室とモードの変更だけを、省ける出来事とみなす', () => {
    const kinds = (self: boolean) =>
      (
        ['privmsg', 'notice', 'action', 'join', 'part', 'quit', 'nick', 'mode', 'topic', 'kick'] as const
      ).filter((kind) => isMinor({ ...say(at('12:00'), 'rin', kind), self }));
    expect(kinds(false)).toEqual(['join', 'part', 'quit', 'mode']);
    expect(kinds(true)).toEqual(['mode']);
  });
  it('日付が変わると、線を入れて続きにしない', () => {
    expect(shape([say(at('23:59', 27), 'kuro'), say(at('00:01'), 'kuro')])).toEqual([
      'day',
      '発言',
      'day',
      '発言',
    ]);
  });
  it('「ここから未読」は、人の発言の前に 1 回だけ入れる', () => {
    const list = [
      say(at('12:00'), 'kuro'),
      say(at('12:01'), 'rin', 'join'),
      say(at('12:01'), 'kuro'),
      say(at('12:02'), 'kuro'),
    ];
    expect(shape(list, list[0]?.id)).toEqual(['day', '発言', '出入り1', 'unread', '発言', '続き']);
    expect(shape(list, list[3]?.id)).toEqual(['day', '発言', '出入り1', '発言', '続き']);
    expect(shape(list, 0)).toEqual(['day', '発言', '出入り1', '発言', '続き']); // すべて未読なら、線は要らない
  });
});

it('一覧の時刻', () => {
  const now = at('12:00');
  expect(
    [
      at('00:00'),
      at('23:59', 27),
      at('00:00', 27),
      at('23:59', 26),
      new Date(2025, 0, 5, 9, 5).getTime(),
    ].map((t) => shortTime(t, now)),
  ).toEqual(['00:00', '昨日', '昨日', '12/26', '2025/1/5']);
  expect(longTime(at('23:59', 27), now)).toBe('昨日 23:59');
});

it('T57: 会話の並び順', () => {
  const conv = (id: number, unread: number, last: number, order = 1 << 30, time = last) =>
    ({ id, unread, order, last: last ? { id: last, time } : undefined }) as Conversation;
  const list = [conv(1, 0, 50, 2), conv(2, 3, 10, 0), conv(3, 0, 90), conv(4, 1, 20, 1), conv(5, 0, 0)];
  expect(sortConversations(list, 'recent').map((c) => c.id)).toEqual([4, 2, 3, 1, 5]);
  expect(sortConversations(list, 'fixed').map((c) => c.id)).toEqual([2, 4, 1, 3, 5]);
  // 時計が戻っても、届いた順に並ぶ。過去ログだけの会話は、その後に、時刻の順に並ぶ
  const odd = [conv(1, 0, 7, 0, 900), conv(2, 0, 8, 0, 100), conv(3, 0, -1, 0, 10), conv(4, 0, -5, 0, 20)];
  expect(sortConversations(odd, 'recent').map((c) => c.id)).toEqual([2, 1, 4, 3]);
});
