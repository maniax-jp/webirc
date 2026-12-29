// 検索の画面。PC では、会話の切り替えにも使う(Ctrl+K)
import { effect, signal } from '@preact/signals';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { call, ignore, loggedOut } from './api';
import { touch, wide } from './device';
import { fold } from './format';
import { Feed, FoundList, From } from './found';
import { rows } from './list';
import { returned } from './place';
import { back } from './router';
import * as store from './store';
import type { Source } from './types';
import { exact, Head } from './ui';

const typingWait = 350; // 打つのをやめてから、探し始めるまでの時間
const shownConversations = 6;

interface Query {
  text: string;
  conv: string; // 会話の番号。空なら、すべて
  nick: string;
  from: string; // 日付(2026-12-28 の形)
  to: string;
}
const nothing: Query = { text: '', conv: '', nick: '', from: '', to: '' };

// 結果から会話に移っても、戻ったときに同じ条件と結果を見せる
const query = signal(nothing);
const others = signal<Source[]>([]); // 一覧に出ていない会話

const feed = new Feed(() => `search?${toParams(query.value)}&`);

function reset(): void {
  query.value = nothing;
  feed.clear();
}
effect(() => {
  if (loggedOut.value) reset();
});

/** 日付の、その日の始まりの時刻を返す。days は、その何日後か */
function dayStart(date: string, days = 0): string {
  const d = new Date(`${date}T00:00`);
  d.setDate(d.getDate() + days);
  return String(d.getTime());
}

function toParams(q: Query): URLSearchParams {
  const params = new URLSearchParams();
  if (q.text.trim()) params.set('q', q.text.trim());
  if (q.conv) params.set('conv', q.conv);
  if (q.nick.trim()) params.set('nick', q.nick.trim());
  if (q.from) params.set('from', dayStart(q.from));
  if (q.to) params.set('to', dayStart(q.to, 1)); // その日の終わりまで
  return params;
}

let field: HTMLInputElement | null = null;
let wanted = false;
/** 検索の語を打つ欄に移る。前の語が残っていれば、打ち直せるように選んでおく */
export function focusSearch(): void {
  wanted = !field;
  field?.focus();
  field?.select();
}

export function Search() {
  // iPhone では、前の語を選んで打ち直すのが面倒なので、開くたびに空にする
  useState(() => touch && !returned() && reset());
  const input = useRef<HTMLInputElement>(null);
  const timer = useRef(0);
  const q = query.value;
  const filtered = [q.conv, q.nick, q.from, q.to].filter(Boolean).length;
  const [open, setOpen] = useState(filtered > 0);
  const [at, setAt] = useState(0); // キーで選んでいるもの

  // useEffect は描いた後に動く。その前に打った文字や、選んだ欄を取り違えないように、すぐに移る
  useLayoutEffect(() => {
    field = input.current;
    if (!touch || wanted) focusSearch();
    call<{ conversations: Source[] }>('GET', 'conversations').then(({ conversations }) => {
      const listed = store.conversations.value;
      others.value = conversations
        .filter((c) => !listed.has(c.id) && c.kind !== 'server')
        .sort((a, b) => a.name.localeCompare(b.name, 'ja'));
    }, ignore);
    return () => {
      field = null;
      wanted = false;
    };
  }, []);

  const run = () => {
    clearTimeout(timer.current);
    if (toParams(query.value).size) feed.reload();
    else feed.clear();
  };
  const change = (more: Partial<Query>, wait = 0) => {
    query.value = { ...query.value, ...more };
    setAt(0);
    clearTimeout(timer.current);
    timer.current = setTimeout(run, wait);
  };

  const word = fold(q.text.trim());
  const matched = word
    ? rows.value.filter((c) => fold(c.name).includes(word)).slice(0, shownConversations)
    : [];
  const found = feed.found.value?.messages ?? [];
  // 会話の名前に一致したものは、Enter ですぐに開ける。発言は、↓ で選んでから開く
  const before = matched.length || 1;
  const selected = found[at - before]?.id;

  const keydown = (e: KeyboardEvent & { currentTarget: HTMLInputElement }) => {
    if (e.isComposing || e.keyCode === 229) return;
    const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
    if (step) {
      e.preventDefault();
      setAt(Math.min(Math.max(at + step, 0), before + found.length - 1));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const chosen = document.querySelector<HTMLElement>('.results a.selected, .results .selected .cover');
      if (touch) e.currentTarget.blur(); // キーボードを閉じて、結果を見せる
      if (chosen && !touch) chosen.click();
      else run();
    } else if (e.key === 'Escape' && !q.text) {
      back();
    }
  };
  // キーで選んだものが、画面に入るようにする
  useEffect(() => {
    if (at) document.querySelector('.results .selected')?.scrollIntoView({ block: 'nearest' });
  }, [at]);

  const text = (name: 'text' | 'nick') => ({
    value: q[name],
    onInput: (e: InputEvent & { currentTarget: HTMLInputElement }) => {
      if (e.isComposing) query.value = { ...query.value, [name]: e.currentTarget.value };
      else change({ [name]: e.currentTarget.value }, typingWait);
    },
    onCompositionEnd: () => change({}, typingWait),
    onKeyDown: keydown,
    ...exact,
  });
  return (
    <>
      <Head title="検索">
        {!wide.value && (
          <button type="button" class="filter-button" aria-expanded={open} onClick={() => setOpen(!open)}>
            絞り込み{filtered > 0 && `(${filtered})`}
          </button>
        )}
      </Head>
      <search class="search">
        <input
          ref={input}
          type="search"
          class="field"
          enterkeyhint="search"
          placeholder={wide.value ? '発言の語句か、会話の名前' : '発言の語句'}
          aria-label="探す語句"
          {...text('text')}
        />
        {(open || wide.value) && (
          <div class="filters">
            <label>
              会話
              <select class="field" value={q.conv} onChange={(e) => change({ conv: e.currentTarget.value })}>
                <option value="">すべて</option>
                {rows.value.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
                {others.value.length > 0 && (
                  <optgroup label="一覧に出ていない会話">
                    {others.value.map((c) => (
                      <option key={c.id} value={c.id}>
                        {c.name}@{c.network}
                      </option>
                    ))}
                  </optgroup>
                )}
              </select>
            </label>
            <label>
              nick
              <input class="field" enterkeyhint="search" {...text('nick')} />
            </label>
            <label>
              いつから
              <input
                type="date"
                class="field"
                value={q.from}
                max={q.to}
                onChange={(e) => change({ from: e.currentTarget.value })}
              />
            </label>
            <label>
              いつまで
              <input
                type="date"
                class="field"
                value={q.to}
                min={q.from}
                onChange={(e) => change({ to: e.currentTarget.value })}
              />
            </label>
          </div>
        )}
      </search>
      <FoundList
        feed={feed}
        words={q.text.split(/\s+/).filter(Boolean)}
        empty="見つかりませんでした"
        selected={selected}
      >
        {matched.map((c, i) => (
          <a key={c.id} class={i === at ? 'jump selected' : 'jump'} href={`#/c/${c.id}`}>
            <From source={c} />
            <span class="note">会話を開く</span>
          </a>
        ))}
        {feed.found.value === null && !matched.length && (
          <p class="empty">
            {feed.busy.value
              ? '探しています…'
              : '空白で区切ると、すべての語を含む発言を探します。全角と半角、大文字と小文字は区別しません'}
          </p>
        )}
      </FoundList>
    </>
  );
}
