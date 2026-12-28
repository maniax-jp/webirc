// いくつかの会話から集めた発言の一覧。キーワードと検索の画面で使う
import { type Signal, signal } from '@preact/signals';
import type { ComponentChildren } from 'preact';
import { useLayoutEffect, useRef } from 'preact/hooks';
import { call, reasonOf } from './api';
import { nickColor } from './format';
import { labelOf } from './list';
import { longTime } from './log';
import * as store from './store';
import type { Found, Message, Source } from './types';
import { Body, Cover } from './ui';

const page = 50;
const loadAhead = 1000; // 下端までこれより近づいたら、続きを読み込む

/** 読み足していく一覧。画面を離れても残しておき、戻ったときに同じ位置を見せる */
export class Feed {
  readonly found: Signal<Found | null> = signal(null);
  readonly problem = signal('');
  readonly busy = signal(false);
  scrolled = 0;
  private latest = 0; // 最後に始めた読み込み

  /** path は、読み込む API。続きを読むときは、後ろに条件を足す */
  constructor(private path: () => string) {}

  /** 読み直す。keep なら、続きまで読んであった分を残して、新しいものを足す */
  async reload(keep = false): Promise<void> {
    const got = await this.read('');
    if (!got) return;
    const old = this.found.value;
    const oldest = got.messages.at(-1)?.id ?? 0;
    const newest = old?.messages[0]?.id;
    if (keep && old && got.more && newest !== undefined && newest >= oldest) {
      const rest = old.messages.filter((m) => m.id < oldest);
      this.found.value = {
        messages: [...got.messages, ...rest],
        more: rest.length ? old.more : got.more,
        convs: { ...old.convs, ...got.convs },
      };
      return;
    }
    if (!keep) this.scrolled = 0;
    this.found.value = got;
  }

  /** 続きを読む */
  async next(): Promise<void> {
    const old = this.found.value;
    const last = old?.messages.at(-1);
    if (!old?.more || !last || this.busy.value) return;
    const got = await this.read(`&before=${last.id}`);
    if (!got || this.found.value !== old) return;
    this.found.value = {
      messages: [...old.messages, ...got.messages],
      more: got.more,
      convs: { ...old.convs, ...got.convs },
    };
  }

  clear(): void {
    this.latest++;
    this.found.value = null;
    this.problem.value = '';
    this.busy.value = false;
    this.scrolled = 0;
  }

  /** 読み込む。待っている間に別の読み込みが始まったら、結果を捨てて null を返す */
  private async read(more: string): Promise<Found | null> {
    const own = ++this.latest;
    this.busy.value = true;
    try {
      const got = await call<Found>('GET', `${this.path()}limit=${page}${more}`);
      if (own !== this.latest) return null;
      this.problem.value = '';
      return got;
    } catch (e) {
      if (own === this.latest) this.problem.value = reasonOf(e);
      return null;
    } finally {
      if (own === this.latest) this.busy.value = false;
    }
  }
}

interface Props {
  feed: Feed;
  words: string[]; // 印を付ける語
  empty: string; // 1 つもないときの説明
  fresh?: boolean; // 読んでいない発言に、印を付ける
  selected?: number; // 選んでいる発言
  children?: ComponentChildren; // 一覧の前に出すもの
}

export function FoundList({ feed, words, empty, fresh = false, selected, children }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const found = feed.found.value;
  const more = () => {
    const b = box.current;
    if (b && b.scrollHeight - b.scrollTop - b.clientHeight < loadAhead) feed.next();
  };
  useLayoutEffect(() => {
    if (box.current) box.current.scrollTop = feed.scrolled;
  }, [feed.found.value === null]);
  useLayoutEffect(more, [found]);
  return (
    <div
      class="results"
      ref={box}
      onScroll={(e) => {
        feed.scrolled = e.currentTarget.scrollTop;
        more();
      }}
    >
      {children}
      {feed.problem.value && <p class="notice">{feed.problem.value}</p>}
      {found?.messages.map((m) => (
        <Item
          key={m.id}
          message={m}
          source={found.convs[m.conv]}
          words={words}
          fresh={fresh}
          selected={m.id === selected}
        />
      ))}
      {found?.more && <p class="more">読み込んでいます…</p>}
      {found && !found.messages.length && <p class="empty">{empty}</p>}
    </div>
  );
}

interface ItemProps {
  message: Message;
  source?: Source;
  words: string[];
  fresh: boolean;
  selected: boolean;
}

function Item({ message: m, source, words, fresh, selected }: ItemProps) {
  const conv = store.conversations.value.get(m.conv);
  const names = ['result'];
  if (fresh && conv && m.id > conv.readId) names.push('new');
  if (selected) names.push('selected');
  return (
    <div class={names.join(' ')}>
      <time>{longTime(m.time)}</time>
      <From source={conv ?? source} />
      <p>
        <b class={`n${nickColor(m.nick)}`}>{m.nick}</b>
        <Body text={m.body} words={words} />
      </p>
      <Cover href={`#/c/${m.conv}/${m.id}`} label="この発言を開く" />
    </div>
  );
}

/** どの会話のものかを示す */
export function From({ source }: { source?: Source }) {
  const label = source && labelOf(source);
  return (
    <span class="from">
      {source?.name}
      {label && <span class="net">{label}</span>}
    </span>
  );
}
