// 発言の欄。下端を基準に積んでいくので、上に過去の発言を足しても、見ている位置は動かない
import { Component, type ComponentChildren, createRef } from 'preact';
import { ignore } from './api';
import { nickColor } from './format';
import { arrange, clock, describe, type Item, isMinor, isSpeech } from './log';
import { look } from './look';
import type { Pending } from './outbox';
import { cancel, resend } from './outbox';
import type { Log, Reply } from './store';
import type { Message } from './types';
import { Body, Cover, Icon } from './ui';

interface Props {
  log: Log;
  replies: Reply[];
  pending: Pending[];
  nick: string; // 自分の nick
  network: string;
  words: string[]; // 印を付けるキーワード
  line: number | null; // この番号より後の発言の前に、「ここから未読」の線を引く
  passed: boolean; // 読み終えたので、線を見せない
  target?: number; // 最初に見せる発言
  jump: number; // 変わったら、未読の始まりを見せ直す
  onOlder: () => Promise<void>;
  onNewer: () => Promise<void>;
  onLatest: () => void; // 途中から読んでいるときに、最新の発言に戻る
  onBottom: (bottom: boolean) => void;
  onEdit: (p: Pending) => void; // 送れなかった発言を、入力欄に戻す
}

const nearBottom = 30; // 下端からこれより近ければ、いちばん下を見ているとみなす
const loadAhead = 1200; // 上端までこれより近づいたら、さらに前を読み込む
const retryWait = 3_000;

interface Anchor {
  element: Element;
  top: number;
}

export class LogView extends Component<Props, { bottom: boolean }> {
  override state = { bottom: true };
  box = createRef<HTMLDivElement>();
  lines = createRef<HTMLDivElement>();
  retry = 0;

  override componentDidMount(): void {
    this.settle();
  }

  override componentWillUnmount(): void {
    clearTimeout(this.retry);
  }

  /** 目当ての発言か、未読の始まりを見せる。未読がすべて画面に入るなら、いちばん下のままにする */
  settle(): void {
    const box = this.box.current;
    if (!box) return;
    const { target } = this.props;
    const first = box.querySelector(target === undefined ? '.newline' : `[data-id="${target}"]`);
    if (first) {
      const distance = first.getBoundingClientRect().top - box.getBoundingClientRect().top;
      // 目当ての行が上に隠れていれば、少し前の発言も見えるところまで戻る
      if (target !== undefined || distance < 0) box.scrollTop += distance - box.clientHeight / 4;
    }
    this.scrolled();
  }

  override getSnapshotBeforeUpdate(prev: Props): Anchor | null {
    const box = this.box.current;
    if (!box || !this.lines.current || prev.jump !== this.props.jump) return null;
    // いちばん下を見ているときは、新しい発言に合わせて進む
    if (box.scrollTop > -nearBottom && !prev.log.newer) return null;
    // そうでなければ、画面の中の行の位置を覚えておき、並べ直した後も同じところに見せる
    const bottom = box.getBoundingClientRect().bottom;
    for (let e = this.lines.current.lastElementChild; e; e = e.previousElementSibling) {
      const { top } = e.getBoundingClientRect();
      if (top < bottom) return { element: e, top };
    }
    return null;
  }

  override componentDidUpdate(prev: Props, _state: unknown, anchor: Anchor | null): void {
    if (prev.jump !== this.props.jump) {
      this.settle();
      return;
    }
    const box = this.box.current;
    const [first, last] = [this.props.log.messages[0], prev.log.messages.at(-1)];
    if (box && first && last && first.id > last.id) {
      box.scrollTop = 0; // 読み直して、見ていた範囲と入れ替わった
    } else if (this.props.pending.some((p) => !prev.pending.some((q) => q.id === p.id))) {
      this.toLatest(); // さかのぼっていても、いま送った発言を見せる
    } else if (box && anchor?.element.isConnected) {
      const moved = anchor.element.getBoundingClientRect().top - anchor.top;
      if (Math.abs(moved) >= 1) box.scrollTop += moved;
    }
    this.scrolled();
  }

  scrolled = (): void => {
    const box = this.box.current;
    if (!box) return;
    const { log } = this.props;
    const bottom = box.scrollTop > -nearBottom;
    if (box.scrollHeight - box.clientHeight + box.scrollTop < loadAhead && log.older) this.load('onOlder');
    if (box.scrollTop > -loadAhead && log.newer) this.load('onNewer');
    if (bottom !== this.state.bottom) this.setState({ bottom });
    this.props.onBottom(bottom && !log.newer);
  };

  load(direction: 'onOlder' | 'onNewer'): void {
    this.props[direction]().catch((e) => {
      ignore(e);
      clearTimeout(this.retry);
      this.retry = setTimeout(this.scrolled, retryWait); // 通信が切れていた。少し待って、また試す
    });
  }

  toLatest = (): void => {
    if (this.box.current) this.box.current.scrollTop = 0;
    if (this.props.log.newer) this.props.onLatest();
  };

  override render({ log, replies, pending, words, line, passed, target, nick, network, onEdit }: Props) {
    const shown = look.value.minor
      ? log.messages
      : log.messages.filter((m) => !isMinor(m) || m.id === target);
    const items = arrange(shown, line);
    const last = log.messages.at(-1)?.id ?? 0;
    return (
      <div class="log-frame">
        {/* biome-ignore lint/a11y/noNoninteractiveTabindex: キーボードでも発言をたどれるようにする */}
        <div class="log" ref={this.box} onScroll={this.scrolled} tabIndex={0} role="log" aria-label="発言">
          <div class="lines" ref={this.lines}>
            {log.older && <p class="more">読み込んでいます…</p>}
            {withReplies(items, replies, last).map((i) =>
              i.type === 'reply' ? (
                <Event key={i.key} time={i.reply.time} cont={i.cont} kind="reply">
                  {i.reply.text}
                </Event>
              ) : i.type === 'message' ? (
                <Row
                  key={i.key}
                  message={i.message}
                  cont={i.cont}
                  words={words}
                  found={i.message.id === target}
                />
              ) : (
                <Line key={i.key} item={i} passed={passed} />
              ),
            )}
            {pending.map((p) => (
              <PendingRow key={p.id} p={p} nick={nick} network={network} onEdit={onEdit} />
            ))}
          </div>
        </div>
        {(!this.state.bottom || log.newer) && (
          <button type="button" class="latest" onClick={this.toLatest}>
            <Icon name="down" size={18} />
            最新へ
          </button>
        )}
      </div>
    );
  }
}

type Shown = Item | { type: 'reply'; key: string; reply: Reply; cont: boolean };

/** 命令への返事を、届いたときの位置に入れる */
function withReplies(items: Item[], replies: Reply[], last: number): Shown[] {
  if (!replies.length) return items;
  const shown: Shown[] = [];
  let next = 0;
  const until = (id: number) => {
    for (let r = replies[next]; r && r.after < id; r = replies[++next]) {
      shown.push({ type: 'reply', key: `r${r.key}`, reply: r, cont: shown.at(-1)?.type === 'reply' });
    }
  };
  for (const item of items) {
    if (item.type === 'message') until(item.message.id);
    else if (item.type === 'moves') until(item.messages[0]?.id ?? 0);
    shown.push(item);
  }
  until(Math.max(last, ...replies.map((r) => r.after)) + 1);
  return shown;
}

function Line({ item, passed }: { item: Exclude<Item, { type: 'message' }>; passed: boolean }) {
  switch (item.type) {
    case 'day':
      return <div class="day">{item.text}</div>;
    case 'unread':
      return <div class={passed ? 'newline passed' : 'newline'}>ここから未読</div>;
    case 'moves': {
      const first = item.messages[0] as Message;
      return (
        <Event time={first.time} cont={item.cont} id={first.id}>
          {item.messages.map(describe).join('、')}
        </Event>
      );
    }
  }
}

/** 発言ではない行: 入退室、モードの変更、命令への返事など */
function Event(props: {
  time: number;
  cont: boolean; // すぐ上の行も出来事で、続けて見せる
  id?: number;
  kind?: string;
  children: ComponentChildren;
}) {
  const names = ['m', 'sys', !props.cont && 'first', props.kind];
  return (
    <div class={names.filter(Boolean).join(' ')} data-id={props.id}>
      <time>{clock(props.time)}</time>
      <span class="who" />
      <p>{props.children}</p>
    </div>
  );
}

interface RowProps {
  message: Message;
  cont: boolean;
  words: string[];
  found?: boolean;
  link?: string; // 押したときに開くところ
}

/** 1 つの発言。新しい発言が届くたびに全部を描き直さないように、変わったものだけを描く */
export class Row extends Component<RowProps> {
  override shouldComponentUpdate(next: RowProps): boolean {
    const p = this.props;
    return (
      p.message !== next.message || p.cont !== next.cont || p.words !== next.words || p.found !== next.found
    );
  }

  override render({ message: m, cont, words, found, link }: RowProps) {
    if (!isSpeech(m)) {
      return (
        <Event time={m.time} cont={cont} id={m.id} kind={found ? 'found' : undefined}>
          <Body text={describe(m)} />
        </Event>
      );
    }
    const names = ['m', cont ? 'cont' : 'first', `k-${m.kind}`];
    if (m.highlight) names.push('hit');
    if (found) names.push('found');
    return (
      <div class={names.join(' ')} data-id={m.id}>
        <time>{clock(m.time)}</time>
        <b class={`who n${nickColor(m.nick)}`}>{m.nick}</b>
        <p>
          {m.kind === 'action' && `* ${m.nick} `}
          <Body text={m.body} words={m.highlight ? words : undefined} />
        </p>
        {link && <Cover href={link} label="この発言を開く" />}
      </div>
    );
  }
}

/** 送っている途中か、送れなかった発言 */
function PendingRow(props: { p: Pending; nick: string; network: string; onEdit: (p: Pending) => void }) {
  const { p, nick, network, onEdit } = props;
  return (
    <div class={p.problem || p.unsendable ? 'm first pending stopped' : 'm first pending'}>
      <time />
      <b class={`who n${nickColor(nick)}`}>{nick}</b>
      <p>{p.rest}</p>
      {p.unsendable && (
        <div class="ask">
          <span>
            「{p.unsendable.join(' ')}」は {network} では送れません
          </span>
          <button type="button" onClick={() => resend(p.id, true)}>
            〓 に置き換えて送る
          </button>
          <button type="button" onClick={() => onEdit(p)}>
            直す
          </button>
        </div>
      )}
      {p.problem && (
        <div class="ask">
          <span>{p.problem}</span>
          <button type="button" onClick={() => resend(p.id)}>
            再送
          </button>
          <button type="button" onClick={() => onEdit(p)}>
            直す
          </button>
          <button type="button" onClick={() => cancel(p.id)}>
            取り消す
          </button>
        </div>
      )}
    </div>
  );
}
