// すべての会話をまたぐ一覧: キーワード、未読のまとめ読み、トピック
import { effect, signal } from '@preact/signals';
import { useEffect } from 'preact/hooks';
import { call, live, loggedOut, reasonOf } from './api';
import { Feed, FoundList, From } from './found';
import { arrange, dayText, longTime } from './log';
import { Row } from './logview';
import { usePlace } from './place';
import * as store from './store';
import type { Message } from './types';
import { Badge, Body, Cover, Head, Icon, useAction } from './ui';

const highlights = new Feed(() => 'keywords?');

export function Keywords() {
  // 開いている間に届いたものと、切れていた間に届いたものも足す
  useEffect(() => {
    if (live.value || !highlights.found.value) highlights.reload(true);
  }, [store.lastHighlight.value, live.value]);
  return (
    <>
      <Head title="キーワード" sub="全チャンネル">
        <a class="icon" href="#/settings" aria-label="キーワードを編集">
          <Icon name="settings" />
        </a>
      </Head>
      <FoundList
        feed={highlights}
        words={store.settings.value.keywords}
        fresh
        empty={
          store.settings.value.keywords.length
            ? 'キーワードを含む発言は、まだありません'
            : 'キーワードを決めると、それを含む発言がここに並びます。右上のボタンから設定できます'
        }
      />
    </>
  );
}

interface Group {
  conv: number;
  messages: Message[]; // 古い順
  older: boolean; // この前にも、読んでいない発言がある
}

// 読んでいる間に位置がずれないように、開いたときの内容のままにして、後から届いた分は押したときに足す
const groups = signal<Group[] | null>(null);
const problem = signal('');
effect(() => {
  if (loggedOut.value) groups.value = null;
});

async function loadUnread(): Promise<void> {
  try {
    groups.value = (await call<{ unread: Group[] }>('GET', 'unread')).unread;
    problem.value = '';
  } catch (e) {
    problem.value = reasonOf(e);
  }
}

export function Unread() {
  const { busy, note, run } = useAction();
  // 読み終えた分は消す。ほかの端末で読んだ分も消える
  const convs = store.conversations.value;
  const shown = (groups.value ?? []).flatMap((g) => {
    const conv = convs.get(g.conv);
    const messages = g.messages.filter((m) => conv && m.id > conv.readId);
    return conv && messages.length ? [{ ...g, conv, messages }] : [];
  });
  const newest = Math.max(0, ...(groups.value ?? []).map((g) => g.messages.at(-1)?.id ?? 0));
  const late =
    groups.value !== null && [...convs.values()].some((c) => c.unread && (c.last?.id ?? 0) > newest);
  const box = usePlace(shown.map((g) => `${g.conv.id}:${g.messages.length}`).join());
  useEffect(() => {
    loadUnread();
  }, []);
  // 何も出ていなければ、位置がずれる心配はないので、すぐに読み込む。読み込めなかったときも、つながったら読む
  const again = !shown.length && (late || problem.value !== '');
  useEffect(() => {
    if (again) loadUnread();
  }, [again && newest, live.value]);
  const readAll = () => run(() => call('POST', 'read-all', { id: newest }));
  return (
    <>
      <Head title="未読をまとめて" sub="全チャンネル" />
      <div class="results unread" ref={box}>
        {problem.value && <p class="notice">{problem.value}</p>}
        {shown.map(({ conv, messages, older }) => (
          <section key={conv.id}>
            <h2>
              <a href={`#/c/${conv.id}`}>
                <From source={conv} />
              </a>
              <Badge count={conv.unread} hit={conv.highlight > 0} />
            </h2>
            {older && <p class="more">これより前の未読は、会話を開いて読んでください</p>}
            {arrange(messages, null).map((i, at) =>
              i.type === 'message' ? (
                <Row
                  key={i.key}
                  message={i.message}
                  cont={i.cont}
                  words={store.settings.value.keywords}
                  link={`#/c/${conv.id}/${i.message.id}`}
                />
              ) : i.type === 'day' && (at > 0 || i.text !== dayText(Date.now())) ? (
                <div key={i.key} class="day">
                  {i.text}
                </div>
              ) : null,
            )}
          </section>
        ))}
        {groups.value === null && !problem.value && <p class="empty">読み込んでいます…</p>}
        {groups.value && !shown.length && !late && <p class="empty">未読はありません</p>}
        {late && shown.length > 0 && (
          <button type="button" class="plain" onClick={loadUnread}>
            後から届いた発言を読み込む
          </button>
        )}
        {shown.length > 0 && (
          <button type="button" class="main-button" disabled={busy} onClick={readAll}>
            すべて既読にする
          </button>
        )}
        {note && <p class="notice">{note}</p>}
      </div>
    </>
  );
}

export function Topics() {
  const list = store.sorted.value.filter((c) => c.topic);
  const box = usePlace(list.map((c) => c.id).join());
  return (
    <>
      <Head title="トピック" sub="全チャンネル" />
      <div class="results" ref={box}>
        {list.map((c) => (
          <div key={c.id} class="result" data-id={c.id}>
            <time>{c.topicAt ? longTime(c.topicAt) : ''}</time>
            <From source={c} />
            <p>
              <Body text={c.topic as string} />
            </p>
            <Cover href={`#/c/${c.id}`} label="このチャンネルを開く" />
          </div>
        ))}
        {!list.length && <p class="empty">トピックのあるチャンネルはありません</p>}
      </div>
    </>
  );
}
