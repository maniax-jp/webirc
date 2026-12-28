// 会話の一覧。広い画面では、左側に出したままにする
import { computed, signal } from '@preact/signals';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { call, ignore, live } from './api';
import { nickColor, plain } from './format';
import { shortTime } from './log';
import { openConv, route } from './router';
import { conversations, networks, settings, sorted, totals } from './store';
import type { Conversation, Network, Settings, Source } from './types';
import { Badge, Icon } from './ui';

const command = /Mac/.test(navigator.userAgent) ? '⌘K' : 'Ctrl K';

let scrolled = 0; // 会話から戻ったときに、同じ位置を見せる

// 押している間に新着で並びが変わると、指の下の行が入れ替わる。離すまでは、前の並びのままにする
const held = signal(false);
let order: number[] = [];
export const rows = computed(() => {
  if (!held.value) order = sorted.value.map((c) => c.id);
  return order.flatMap((id) => conversations.value.get(id) ?? []); // 未読の数などは、いまのものにする
});
/** 並びを変えないようにするか、元に戻す */
export function hold(on: boolean): void {
  held.value = on;
}
for (const name of ['pointerup', 'pointercancel']) {
  // 押したことになる(click が届く)のは、離した少し後
  addEventListener(name, () => setTimeout(hold, 100, false));
}

export function List() {
  const box = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (box.current) box.current.scrollTop = scrolled;
  }, []);
  const { unread, highlight } = totals.value;
  const at = (page: string) => (route.value.page === page ? 'page' : undefined);
  return (
    <nav class="list" aria-label="会話の一覧">
      <header class="list-head">
        <h1>チャンネル</h1>
        <div class="icons">
          <a class="icon find" href="#/search" aria-label="検索" aria-current={at('search')}>
            <Icon name="search" />
            <span class="text">検索・移動</span>
            <kbd class="text">{command}</kbd>
          </a>
          <a class="icon narrow" href="#/join" aria-label="チャンネルに参加">
            <Icon name="plus" size={24} />
          </a>
          <a class="icon narrow" href="#/settings" aria-label="設定">
            <Icon name="settings" />
          </a>
        </div>
        <div class="quick">
          <a href="#/keywords" aria-current={at('keywords')}>
            キーワード
            <Badge count={highlight} hit />
          </a>
          <a href="#/unread" aria-current={at('unread')}>
            未読をまとめて
            <Badge count={unread} />
          </a>
          <a class="broad" href="#/topics" aria-current={at('topics')}>
            トピック
          </a>
        </div>
      </header>
      {live.value &&
        networks.value
          .filter((n) => n.state !== 'connected')
          .map((n) => (
            <p key={n.name} class="notice">
              {n.name} に<Waiting network={n} />
            </p>
          ))}
      <div class="tools">
        <button type="button" onClick={() => setOrder(settings.value.order === 'fixed' ? 'recent' : 'fixed')}>
          {settings.value.order === 'fixed' ? '固定の順' : '未読・新着順'}
        </button>
        <a href="#/topics">トピック一覧</a>
      </div>
      <div
        class="rows"
        ref={box}
        onPointerDown={() => hold(true)}
        onScroll={(e) => {
          scrolled = e.currentTarget.scrollTop;
        }}
      >
        {rows.value.map((c) => (
          <Row key={c.id} conv={c} on={c.id === openConv.value} />
        ))}
        {!rows.value.length && <p class="empty">{live.value ? '会話がありません' : '読み込んでいます…'}</p>}
        <a class="add broad" href="#/join" aria-current={at('join')}>
          + チャンネルに参加
        </a>
      </div>
      <footer class="foot broad">
        <span class="t">
          <b class={`n${nickColor(networks.value[0]?.nick ?? '')}`}>{networks.value[0]?.nick}</b>
          <small>{networks.value.filter((n) => n.state === 'connected').length} ネットワークに接続中</small>
        </span>
        <a class="icon" href="#/settings" aria-label="設定" aria-current={at('settings')}>
          <Icon name="settings" size={19} />
        </a>
      </footer>
    </nav>
  );
}

/** 一覧の並べ方を変える。すべての端末に効く */
export function setOrder(order: Settings['order']): void {
  settings.value = { ...settings.value, order };
  call('PUT', 'settings', settings.value).catch(ignore); // 届かなければ、つなぎ直したときに元に戻る
}

/** 会話名の横に付ける説明。1 つ目のネットワークのチャンネルには付けない */
export function labelOf(c: Source): string {
  const other = networks.value[0]?.name === c.network ? '' : c.network;
  return [c.kind === 'query' ? '1対1' : '', other].filter(Boolean).join(' ');
}

function Row({ conv: c, on }: { conv: Conversation; on: boolean }) {
  const label = labelOf(c);
  const names = ['row'];
  if (c.unread) names.push('unread');
  if (c.kind === 'channel' && !c.joined) names.push('out');
  return (
    <a class={names.join(' ')} href={`#/c/${c.id}`} aria-current={on ? 'page' : undefined}>
      <span class="name">
        <span class="t">{c.name}</span>
        {label && <span class="net">{label}</span>}
      </span>
      <time class="num">{c.last && shortTime(c.last.time)}</time>
      <span class="last">{c.last && `${c.last.nick}: ${plain(c.last.body)}`}</span>
      <span class="count">
        <Badge count={c.unread} hit={c.highlight > 0} />
      </span>
    </a>
  );
}

/** つながっていない理由と、次につなぐまでの時間 */
export function Waiting({ network: n }: { network: Network }) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  const wait = n.state === 'waiting' && n.retryAt ? Math.max(Math.ceil((n.retryAt - now) / 1000), 0) : 0;
  const notes = [n.reason, wait && `${wait} 秒後に再試行`].filter(Boolean).join('、');
  return <>再接続しています{notes && `(${notes})`}</>;
}
