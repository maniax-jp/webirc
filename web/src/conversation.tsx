// 会話の画面
import { useSignal, useSignalEffect } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { call, live, reasonOf } from './api';
import { Compose, putBack } from './compose';
import { remember } from './device';
import { LogView } from './logview';
import { cancel, pending } from './outbox';
import { watching } from './presence';
import * as store from './store';
import type { Conversation } from './types';
import { BackButton, Icon } from './ui';

const reach = 1000; // 未読がこれより多いときは、線の位置まではさかのぼらない

const patience = 2_000; // 読み込みに時間がかかるときは、読み込んである分だけで画面を出す

/** 「ここから未読」の線を引けるところまで、発言を読み込む */
async function loadUntil(id: number, line: number | null): Promise<void> {
  const log = store.logOf(id);
  if (!log.value) await store.loadLatest(id);
  while (line !== null && log.value?.older && log.value.messages.length < reach) {
    const first = log.value.messages[0];
    if (!first || first.id <= line) return;
    await store.loadOlder(id, 500);
  }
}

export function ConversationPage({ id }: { id: number }) {
  const conv = store.conversations.value.get(id);
  if (!conv) return <Missing />;
  return (
    <>
      <Header conv={conv} />
      <Messages key={id} conv={conv} />
      {conv.kind === 'channel' && !conv.joined && <NotJoined conv={conv} />}
      <Compose key={`c${id}`} conv={conv} />
    </>
  );
}

function Missing() {
  // つないだ直後は、まだ会話の一覧が届いていないことがある
  return (
    <>
      <header class="head">
        <BackButton />
      </header>
      <p class="empty">{live.value ? 'この会話は一覧にありません' : '読み込んでいます…'}</p>
    </>
  );
}

function Header({ conv }: { conv: Conversation }) {
  const count = conv.kind === 'channel' ? `${conv.network} ・ ${conv.members}人` : conv.network;
  return (
    <header class="head">
      <BackButton except={conv.unread} />
      <div class="title">
        <h1>{conv.name}</h1>
        <span class="sub num">{count}</span>
      </div>
      <div class="topic" title={conv.topic}>
        {conv.topic}
      </div>
      <a class="icon" href={`#/c/${conv.id}/info`} aria-label="参加者とチャンネルの設定">
        <Icon name="people" />
      </a>
    </header>
  );
}

function Messages({ conv }: { conv: Conversation }) {
  const { id } = conv;
  const log = store.logOf(id).value;
  // 開いたときに未読があれば、そこに線を引く
  const line = useSignal(conv.unread > 0 ? conv.readId : null);
  const bottom = useSignal(false); // いちばん下を見ているか
  const jump = useSignal(0);
  const [ready, setReady] = useState(false);
  const [problem, setProblem] = useState('');

  useEffect(() => {
    remember('last', id);
    const timer = setTimeout(() => setReady(true), patience);
    loadUntil(id, line.value)
      .catch((e) => setProblem(reasonOf(e)))
      .finally(() => setReady(true));
    return () => {
      clearTimeout(timer);
      store.trim(id);
    };
  }, [id]);

  // つながっていなくて読めなかったときは、つながってから読む
  useSignalEffect(() => {
    if (live.value && !store.logOf(id).peek())
      store.loadLatest(id).then(
        () => setProblem(''),
        () => {},
      );
  });

  const seen = useRef(live.peek());
  useSignalEffect(() => {
    const c = store.conversations.value.get(id);
    const last = store.logOf(id).value?.messages.at(-1);
    const reading = watching.value === id && bottom.value;
    // 切れていた間の発言が、画面にそろうまで待つ
    if (!c || !live.value || !last || last.id < (c.last?.id ?? 0)) return;
    const resumed = seen.current !== live.value;
    seen.current = live.value;
    if (!c.unread) return;
    if (!reading || resumed) line.value = c.readId; // まだ見ていないので、線を引き直す
    if (reading && resumed) {
      // 開いたときと同じように、未読の始まりから見せる。既読にするのは、下まで見てから
      bottom.value = false;
      const show = () => {
        jump.value++;
      };
      loadUntil(id, c.readId).then(show, show);
    } else if (reading) {
      store.markRead(id, last.id);
      store.trim(id, 2000); // 開いたまま何日もたったとき
    }
  });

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
      jump={jump.value}
      onOlder={() => store.loadOlder(id)}
      onNewer={async () => {}}
      onLatest={() => {}}
      onBottom={(b) => {
        bottom.value = b;
      }}
      onEdit={(p) => {
        cancel(p.id);
        putBack(p.rest);
      }}
    />
  );
}

/** 参加していないチャンネルで、入り直せるようにする */
function NotJoined({ conv }: { conv: Conversation }) {
  const [state, setState] = useState<{ busy: boolean; problem: string }>({ busy: false, problem: '' });
  const online = store.networkOf(conv)?.state === 'connected';
  const join = async () => {
    setState({ busy: true, problem: '' });
    try {
      await call('POST', 'join', { network: conv.network, name: conv.name });
      setState({ busy: false, problem: '' });
    } catch (e) {
      setState({ busy: false, problem: reasonOf(e) });
    }
  };
  if (!online) return <p class="notice">{conv.network} につながっていません</p>;
  return (
    <div class="notice ask">
      <span>{state.problem || conv.problem || 'このチャンネルに参加していません'}</span>
      <button type="button" disabled={state.busy} onClick={join}>
        参加
      </button>
    </div>
  );
}
