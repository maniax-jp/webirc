// 会話の画面
import { effect, type Signal, untracked, useComputed, useSignal, useSignalEffect } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { call, ignore, live, reasonOf } from './api';
import { Compose, putBack } from './compose';
import { remember, touch, wide } from './device';
import { plain } from './format';
import { LogView } from './logview';
import { NotifyLevel } from './members';
import { cancel, pending } from './outbox';
import { watching } from './presence';
import { go } from './router';
import * as store from './store';
import type { Conversation } from './types';
import { BackButton, Head, Icon, useAction } from './ui';

const reach = 1000; // 未読がこれより多いときは、線の位置まではさかのぼらない
const lineStays = 3_000; // 「ここから未読」の線は、読み終えてからも、これだけの間は消さない

const patience = 2_000; // 読み込みに時間がかかるときは、読み込んである分だけで画面を出す
const again = 1_000; // 読めなかったときに、読み直すまでの時間

/** 「ここから未読」の線を引けるところまで、発言を読み込む。線の位置は、読み込んでいる間に決まることもある */
async function loadUntil(id: number, line: Signal<number | null>): Promise<void> {
  const log = store.logOf(id);
  if (!store.isLoaded(id)) await store.loadLatest(id);
  while (line.value !== null && log.value?.older && log.value.messages.length < reach) {
    const first = log.value.messages[0];
    if (!first || first.id <= line.value) return;
    await store.loadOlder(id, 500);
  }
}

export function ConversationPage({ id, message }: { id: number; message?: number }) {
  const conv = store.conversations.value.get(id);
  if (!conv) return <Hidden key={id} id={id} message={message} />;
  return (
    <>
      <Header conv={conv} />
      <Messages key={`${id}/${message}`} conv={conv} target={message} />
      {conv.kind === 'channel' && !conv.joined && <NotJoined conv={conv} />}
      <Compose key={`c${id}`} conv={conv} />
    </>
  );
}

function Empty({ text }: { text: string }) {
  return (
    <>
      <Head title="" />
      <p class="empty">{text}</p>
    </>
  );
}

/** 一覧に出していない会話: 退出したチャンネル、閉じた 1 対 1、サーバからのお知らせ。過去の発言を読むだけにする */
function Hidden({ id, message }: { id: number; message?: number }) {
  const [conv, setConv] = useState<Conversation | null>(null);
  const [problem, setProblem] = useState('');
  const connected = live.value !== '';
  useEffect(() => {
    // つながる前は、会話の一覧がまだ届いていないだけかもしれない。一度出したら、切れても出し続ける
    if (!connected || conv) return;
    call<Conversation>('GET', `conversations/${id}`).then(
      (c) => setConv({ ...c, unread: 0 }),
      (e) => setProblem(reasonOf(e)),
    );
  }, [connected]);
  if (!conv) return <Empty text={problem || '読み込んでいます…'} />;
  return (
    <>
      <Head title={conv.kind === 'server' ? 'サーバからのお知らせ' : conv.name} sub={conv.network} />
      <Messages key={message} conv={conv} target={message} />
      {conv.kind !== 'server' && <NotJoined conv={conv} />}
    </>
  );
}

function Header({ conv }: { conv: Conversation }) {
  const count = conv.kind === 'channel' ? `${conv.network} ・ ${conv.members}人` : conv.network;
  const info = `#/c/${conv.id}/info`;
  return (
    <header class="head">
      <BackButton except={conv.unread} />
      <div class="title">
        <h1>{conv.name}</h1>
        <span class="sub num">{count}</span>
      </div>
      <a class="topic" href={info} title={conv.topic} tabIndex={-1}>
        {conv.topic && plain(conv.topic)}
      </a>
      {wide.value && <Bell key={conv.id} conv={conv} />}
      <a class="icon" href={info} aria-label="参加者とチャンネルの設定">
        <Icon name="people" />
      </a>
    </header>
  );
}

/** 広い画面では、通知の範囲を見出しから変えられる */
function Bell({ conv }: { conv: Conversation }) {
  return (
    <>
      <button type="button" class={`icon bell ${conv.notify}`} popovertarget="bell" aria-label="通知の範囲">
        <Icon name={conv.notify === 'none' ? 'mute' : 'bell'} size={18} />
      </button>
      <div popover="auto" id="bell" class="menu">
        <NotifyLevel conv={conv} name="bell" />
      </div>
    </>
  );
}

/** 切れていた間の発言が、画面にそろったか */
function complete(id: number): boolean {
  const last = store.logOf(id).value?.messages.at(-1)?.id;
  const newest = store.conversations.value.get(id)?.last?.id ?? Number.NEGATIVE_INFINITY;
  return live.value !== '' && store.isLoaded(id) && last !== undefined && last >= newest;
}

/** 通知から開いた直後は、その発言がまだ届いていないことがある。そろうまで待つ。時間がかかりすぎたら false を返す */
const untilComplete = (id: number, wait = 15_000) =>
  new Promise<boolean>((resolve) => {
    const finish = (done: boolean) => {
      clearTimeout(timer);
      stop();
      resolve(done);
    };
    const timer = setTimeout(finish, wait, false);
    const stop = effect(() => {
      if (complete(id)) queueMicrotask(() => finish(true));
    });
  });

function Messages({ conv, target }: { conv: Conversation; target?: number }) {
  const { id } = conv;
  const around = useSignal<store.Log | null>(null); // 過去の発言を開いたとき。最新の発言まで続いていない範囲
  const log = around.value ?? store.logOf(id).value;
  const line = useSignal<number | null>(null); // この番号より後が、未読だった
  const bottom = useSignal(false); // いちばん下を見ているか
  const jump = useSignal(0);
  const [ready, setReady] = useState(false);
  const [problem, setProblem] = useState('');
  const placing = useSignal(0); // 見せる位置を決めている途中の処理の数
  const failed = useSignal(false);
  // 見せる位置が決まったか。決まるまでは、いちばん下が見えていても、見たことにしない
  const placed = useComputed(() => !placing.value && !failed.value);

  /** load が終わったら、目当ての発言か、未読の始まりを見せる */
  const place = async (load: Promise<void>) => {
    placing.value++;
    try {
      await load;
    } finally {
      bottom.value = false; // 移った先がいちばん下なら、LogView が知らせてくる
      jump.value++;
      placing.value--;
    }
  };
  const load = async () => {
    if (target === undefined) return loadUntil(id, line);
    if (!store.isLoaded(id)) await store.loadLatest(id);
    if (await untilComplete(id)) around.value = await store.loadAround(id, target);
  };
  const open = () => {
    failed.value = false;
    // 開いたときに未読があれば、そこに線を引く
    const { unread, readId } = store.conversations.value.get(id) ?? conv;
    line.value = unread > 0 ? readId : null;
    if (!store.logOf(id).peek()) setReady(false);
    const timer = setTimeout(() => setReady(true), patience);
    place(load())
      .then(
        () => setProblem(''),
        (e) => {
          setProblem(reasonOf(e));
          failed.value = true;
        },
      )
      .finally(() => {
        clearTimeout(timer);
        setReady(true);
      });
  };
  useEffect(() => {
    remember('last', id);
    open();
    return () => store.trim(id);
  }, [id]);
  // 読めなかったときは、つながるのを待って読み直す
  useSignalEffect(() => {
    if (!failed.value || !live.value) return;
    const timer = setTimeout(open, again);
    return () => clearTimeout(timer);
  });
  // 切れていた間の発言が多すぎて、続きが抜けたときも、開いたときと同じように読み直す
  useSignalEffect(() => {
    const lacking = !around.value && store.logOf(id).value?.newer && live.value;
    if (lacking && placed.value) untracked(open);
  });

  const reading = useComputed(() => watching.value === id && bottom.value && placed.value);
  // 見ていない間に届いたら、そこに線を引き直す。useSignalEffect は、次に描くときまで待つ。
  // その間に画面が表に戻ると、見ていたことになってしまうので、使わない
  useEffect(
    () =>
      effect(() => {
        const c = store.conversations.value.get(id);
        if (c?.unread && !reading.value && complete(id)) line.value = c.readId;
      }),
    [],
  );
  const seen = useRef(live.peek());
  useSignalEffect(() => {
    const c = store.conversations.value.get(id);
    const last = store.logOf(id).value?.messages.at(-1);
    if (!placed.value || !c || !last || !complete(id)) return;
    const resumed = seen.current !== live.value;
    seen.current = live.value;
    if (!c.unread || !bottom.value) return;
    if (resumed) {
      // 開いたときと同じように、未読の始まりから見せる。既読にするのは、下まで見てから
      line.value = c.readId;
      untracked(() => place(loadUntil(id, line))).catch(ignore);
    } else if (reading.value) {
      store.markRead(id, last.id);
      store.trim(id, 2000); // 開いたまま何日もたったとき
    }
  });

  // いちばん下まで読んで少したった後に、画面に触れるか、キーを押したら、線を消す。
  // 消すと上の行が動くので、押している間は消さない。キーボードを閉じたことは、focusout でわかる。
  // PC では、ほかのアプリに移っただけでも focusout になるので、使わない
  const passed = useSignal<number | null>(null); // 消した線
  const done = useComputed(
    () => line.value !== passed.value && reading.value && !store.conversations.value.get(id)?.unread,
  );
  useSignalEffect(() => {
    if (!done.value) return;
    const names = ['pointerup', 'touchmove', 'wheel', 'keydown', ...(touch ? ['focusout'] : [])];
    const erase = () => {
      passed.value = line.value;
    };
    const stop = new AbortController();
    const timer = setTimeout(() => {
      for (const name of names) {
        addEventListener(name, erase, { capture: true, passive: true, signal: stop.signal });
      }
    }, lineStays);
    return () => {
      clearTimeout(timer);
      stop.abort();
    };
  });

  const extending = useRef(false);
  const extend = async (to: 'before' | 'after') => {
    const log = around.value;
    if (!log || extending.current) return;
    extending.current = true;
    try {
      around.value = await store.extend(id, log, to);
    } finally {
      extending.current = false;
    }
  };

  if (!log || !ready)
    return (
      <div class="log-frame">
        <p class="empty">{problem || '読み込んでいます…'}</p>
      </div>
    );
  return (
    <LogView
      log={log}
      replies={store.repliesOf(id).value}
      pending={pending.value.filter((p) => p.conv === id)}
      nick={store.networkOf(conv)?.nick ?? ''}
      network={conv.network}
      words={store.settings.value.keywords}
      line={line.value}
      passed={line.value === passed.value}
      target={target}
      jump={jump.value}
      onOlder={() => (around.value ? extend('before') : store.loadOlder(id))}
      onNewer={() => extend('after')}
      onLatest={() => go(`#/c/${id}`, true)}
      onBottom={(b) => {
        bottom.value = b;
      }}
      onEdit={(p) => {
        cancel(p.id);
        putBack(id, p.rest);
      }}
    />
  );
}

/** 参加していないチャンネルや、閉じた 1 対 1 の会話に、戻れるようにする */
function NotJoined({ conv }: { conv: Conversation }) {
  const { busy, note, run } = useAction();
  const network = store.networkOf(conv);
  if (!network) return <p class="notice">{conv.network} は、いまの設定にありません</p>;
  if (network.state !== 'connected') return <p class="notice">{conv.network} につながっていません</p>;
  const channel = conv.kind === 'channel';
  const target = channel ? { name: conv.name } : { nick: conv.name };
  return (
    <div class="notice ask">
      <span>
        {note || conv.problem || (channel ? 'このチャンネルに参加していません' : 'この会話は閉じています')}
      </span>
      <button
        type="button"
        disabled={busy}
        onClick={() =>
          run(async () => {
            await call('POST', 'join', { network: conv.network, ...target });
          })
        }
      >
        {channel ? '参加' : '開く'}
      </button>
    </div>
  );
}
