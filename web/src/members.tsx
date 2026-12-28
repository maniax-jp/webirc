// 参加者の一覧と、会話の詳細
import { useEffect, useState } from 'preact/hooks';
import { call, reasonOf } from './api';
import { nickColor } from './format';
import { longTime } from './log';
import { go } from './router';
import * as store from './store';
import type { Conversation, Member, Notify } from './types';
import { Body, Head } from './ui';

const rank = (m: Member) => (/[~&@]/.test(m.symbols) ? 'オペ' : m.symbols ? '発言権あり' : '参加者');

export function Members({ conv }: { conv: Conversation }) {
  useEffect(() => store.refreshMembers(conv.id), [conv.id]);
  const list = store.membersOf(conv.id).value;
  if (!list || !conv.joined) return null;
  const groups = Map.groupBy(list, rank);
  return (
    <>
      {[...groups].map(([name, members]) => (
        <section key={name}>
          <h2 class="num">
            {name} {members.length}人
          </h2>
          <ul>
            {members.map((m) => (
              <li key={m.nick}>
                <button
                  type="button"
                  class={`n${nickColor(m.nick)}`}
                  onClick={() => talk(conv.network, m.nick)}
                >
                  {m.nick}
                </button>
              </li>
            ))}
          </ul>
        </section>
      ))}
    </>
  );
}

/** 1 対 1 の会話を始める */
async function talk(network: string, nick: string): Promise<void> {
  const { id } = await call<{ id: number }>('POST', 'join', { network, nick });
  go(`#/c/${id}`);
}

const levels: [Notify, string][] = [
  ['all', 'すべての発言'],
  ['keyword', 'キーワードだけ'],
  ['none', 'なし'],
];

/** 何を通知するかの選択 */
export function NotifyLevel({ conv, name }: { conv: Conversation; name: string }) {
  const [problem, setProblem] = useState('');
  const change = (notify: Notify) =>
    call('PATCH', `conversations/${conv.id}`, { notify }).then(
      () => setProblem(''),
      (e) => setProblem(reasonOf(e)),
    );
  return (
    <>
      <h2>通知</h2>
      <fieldset class="choice">
        {levels.map(([value, text]) => (
          <label key={value}>
            <input type="radio" name={name} checked={conv.notify === value} onChange={() => change(value)} />
            {text}
          </label>
        ))}
      </fieldset>
      {problem && <p class="note">{problem}</p>}
    </>
  );
}

export function Info({ id }: { id: number }) {
  const conv = store.conversations.value.get(id);
  const [problem, setProblem] = useState('');
  if (!conv) return <Head title="" />;
  const channel = conv.kind === 'channel';
  const setTopic = (topic: string) =>
    call('PATCH', `conversations/${id}`, { topic }).then(
      () => setProblem(''),
      (e) => {
        setProblem(reasonOf(e));
        throw e;
      },
    );
  const leave = async () => {
    try {
      await call('DELETE', `conversations/${id}`);
      go('#/', true);
    } catch (e) {
      setProblem(reasonOf(e));
    }
  };
  return (
    <>
      <Head title={conv.name} sub={conv.network} />
      <div class="page">
        {problem && <p class="notice">{problem}</p>}
        {channel && <Topic key={conv.topic} conv={conv} save={setTopic} />}
        <section>
          <NotifyLevel conv={conv} name="notify" />
        </section>
        {channel && (
          <div class="people">
            <Members conv={conv} />
          </div>
        )}
        <Leave text={channel ? '退出する' : 'この会話を閉じる'} sure={channel} leave={leave} />
      </div>
    </>
  );
}

function Topic({ conv, save }: { conv: Conversation; save: (topic: string) => Promise<void> }) {
  const [text, setText] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const submit = async (e: Event) => {
    e.preventDefault();
    setBusy(true);
    await save(text ?? '').then(
      () => setText(null),
      () => {},
    );
    setBusy(false);
  };
  return (
    <section>
      <h2>トピック</h2>
      {text === null ? (
        <>
          <p class="full-topic">{conv.topic ? <Body text={conv.topic} /> : 'なし'}</p>
          {conv.topicBy && (
            <p class="note">
              {conv.topicBy}
              {conv.topicAt && ` ・ ${longTime(conv.topicAt)}`}
            </p>
          )}
          {conv.joined && (
            <button type="button" class="plain" onClick={() => setText(conv.topic ?? '')}>
              変更する
            </button>
          )}
        </>
      ) : (
        <form onSubmit={submit}>
          <textarea class="field" rows={2} value={text} onInput={(e) => setText(e.currentTarget.value)} />
          <div class="ask">
            <button type="submit" disabled={busy}>
              変更する
            </button>
            <button type="button" onClick={() => setText(null)}>
              やめる
            </button>
          </div>
        </form>
      )}
    </section>
  );
}

function Leave({ text, sure, leave }: { text: string; sure: boolean; leave: () => void }) {
  const [asking, setAsking] = useState(false);
  return asking ? (
    <div class="ask">
      <span>退出しますか?</span>
      <button type="button" onClick={leave}>
        退出する
      </button>
      <button type="button" onClick={() => setAsking(false)}>
        やめる
      </button>
    </div>
  ) : (
    <button type="button" class="plain danger" onClick={() => (sure ? setAsking(true) : leave())}>
      {text}
    </button>
  );
}
