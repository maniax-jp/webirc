// 設定の画面
import { useEffect, useState } from 'preact/hooks';
import { call, ignore, loggedOut } from './api';
import { setOrder, Waiting } from './list';
import { longTime } from './log';
import { look, setLook } from './look';
import * as push from './push';
import * as store from './store';
import type { Session } from './types';
import { Head, useAction } from './ui';

export function Settings() {
  return (
    <>
      <Head title="設定" />
      <div class="page">
        <Notifications />
        <Appearance />
        <Keywords />
        <Order />
        <Connections />
        <Devices />
        {store.release.value && <p class="note">webirc {store.release.value}</p>}
      </div>
    </>
  );
}

const explanations: Record<push.Status, string> = {
  install:
    'iPhone では、ホーム画面に追加したアプリで通知を受け取れます。Safari の共有ボタンから「ホーム画面に追加」を選び、追加されたアイコンから開いて、この画面で通知を入れてください。',
  unsupported: 'このブラウザでは、通知を使えません。',
  denied: '通知が禁止されています。端末の設定で、このアプリの通知を許可してから、開き直してください。',
  off: 'キーワードを含む発言と、1 対 1 の発言を知らせます。',
  on: 'この端末に届きます。何を知らせるかは、会話ごとに変えられます。',
};

function Notifications() {
  const { busy, note, run } = useAction();
  const status = push.status.value;
  const test = async () => {
    await call('POST', 'push/test');
    return '送りました。数秒で届きます';
  };
  return (
    <section>
      <h2>通知</h2>
      <p class="note">{explanations[status]}</p>
      <div class="buttons">
        {status === 'off' && (
          <button type="button" class="plain" disabled={busy} onClick={() => run(push.enable)}>
            {busy ? '登録しています…' : '通知を受け取る'}
          </button>
        )}
        {status === 'on' && (
          <>
            <button type="button" class="plain" disabled={busy} onClick={() => run(test)}>
              試しに送る
            </button>
            <button type="button" class="plain" disabled={busy} onClick={() => run(push.disable)}>
              受け取るのをやめる
            </button>
          </>
        )}
      </div>
      {(note || push.trouble.value) && <p class="note">{note || push.trouble.value}</p>}
    </section>
  );
}

/** いくつかの中から 1 つを選ぶ。横に並べたボタンの形で出す */
function Choice<T extends string>(props: {
  label: string;
  options: [T, string][];
  value: T;
  onChange: (value: T) => void;
}) {
  return (
    <fieldset class="segments">
      <legend>{props.label}</legend>
      <div>
        {props.options.map(([value, text]) => (
          <label key={value}>
            <input
              type="radio"
              name={props.label}
              checked={props.value === value}
              onChange={() => props.onChange(value)}
            />
            <span>{text}</span>
          </label>
        ))}
      </div>
    </fieldset>
  );
}

function Appearance() {
  const { theme, dense, minor } = look.value;
  return (
    <section>
      <h2>この端末の表示</h2>
      <Choice
        label="明るさ"
        options={[
          ['auto', '自動'],
          ['light', 'ライト'],
          ['dark', 'ダーク'],
        ]}
        value={theme}
        onChange={(theme) => setLook({ theme })}
      />
      <Choice
        label="密度"
        options={[
          ['standard', '標準'],
          ['dense', '高密度'],
        ]}
        value={dense ? 'dense' : 'standard'}
        onChange={(value) => setLook({ dense: value === 'dense' })}
      />
      <p class="note">高密度では、余白と改行を詰めて、1 画面に多くの発言を出します。</p>
      <Choice
        label="入退室とモード変更"
        options={[
          ['hide', '隠す'],
          ['show', '出す'],
        ]}
        value={minor ? 'show' : 'hide'}
        onChange={(value) => setLook({ minor: value === 'show' })}
      />
      <p class="note">
        隠すのは、ほかの人の参加・退出・切断と、モードの変更です。改名、キック、トピックの変更は、いつも出します。
      </p>
    </section>
  );
}

function Order() {
  return (
    <section>
      <h2>チャンネルの並び順</h2>
      <Choice
        label="並び順"
        options={[
          ['recent', '未読・新着順'],
          ['fixed', '固定の順'],
        ]}
        value={store.settings.value.order}
        onChange={setOrder}
      />
      <p class="note">すべての端末で同じになります。固定の順は、設定ファイルに書いた順です。</p>
    </section>
  );
}

function Connections() {
  return (
    <section>
      <h2>接続の状況</h2>
      <ul class="items">
        {store.networks.value.map((n) => (
          <li key={n.name}>
            <div>
              <b>{n.name}</b>
              <p class="note">
                {n.state === 'connected' ? (
                  <>
                    {n.server} に接続中 ・ nick は {n.nick}
                  </>
                ) : (
                  <Waiting network={n} />
                )}
              </p>
            </div>
            {n.serverId && (
              <a class="plain" href={`#/c/${n.serverId}`}>
                お知らせ
              </a>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}

function Devices() {
  const { busy, note, run } = useAction();
  const [list, setList] = useState<Session[]>([]);
  const [current, setCurrent] = useState(0);
  const load = async () => {
    const got = await call<{ sessions: Session[]; current: number }>('GET', 'sessions');
    setList(got.sessions);
    setCurrent(got.current);
  };
  useEffect(() => {
    run(load);
  }, []);
  const end = (id: number) =>
    run(async () => {
      await call('DELETE', `sessions/${id}`);
      await load();
    });
  const logout = async () => {
    if (push.status.value === 'on') await push.disable().catch(ignore);
    await call('POST', 'logout');
    loggedOut.value = true;
  };
  return (
    <section>
      <h2>ログイン中の端末</h2>
      <ul class="items">
        {list.map((s) => (
          <li key={s.id}>
            <div>
              <b>{s.device}</b>
              <p class="note">
                {s.id === current ? 'この端末' : `最後に使ったのは ${longTime(s.used)}`} ・ ログインは{' '}
                {longTime(s.created)}
              </p>
            </div>
            {s.id !== current && (
              <button type="button" class="plain danger" disabled={busy} onClick={() => end(s.id)}>
                ログアウトさせる
              </button>
            )}
          </li>
        ))}
      </ul>
      <button type="button" class="plain danger" disabled={busy} onClick={() => run(logout)}>
        この端末からログアウト
      </button>
      {note && <p class="note">{note}</p>}
    </section>
  );
}

const toList = (text: string) => [...new Set(text.split('\n').map((l) => l.trim()))].filter(Boolean);

const same = (a: string[], b: string[]) => a.join('\n') === b.join('\n');

function Keywords() {
  const { busy, note, run } = useAction();
  const saved = store.settings.value;
  // 書き換えている途中の文。null なら、保存してあるとおりに見せる
  const [keywords, setKeywords] = useState<string | null>(null);
  const [stopwords, setStopwords] = useState<string | null>(null);
  const next = {
    keywords: keywords === null ? saved.keywords : toList(keywords),
    stopwords: stopwords === null ? saved.stopwords : toList(stopwords),
  };
  const unchanged = same(next.keywords, saved.keywords) && same(next.stopwords, saved.stopwords);
  const save = async () => {
    store.settings.value = await call<typeof saved>('PATCH', 'settings', next);
    setKeywords(null);
    setStopwords(null);
  };
  return (
    <section>
      <h2>キーワード</h2>
      <p class="note">
        ここに書いた語を含む発言に印を付けて、知らせます。1 行に 1 つ書きます。大文字と小文字は区別しません。
      </p>
      <textarea
        class="field"
        rows={Math.max(next.keywords.length + 1, 2)}
        value={keywords ?? saved.keywords.join('\n')}
        aria-label="キーワード"
        autocapitalize="off"
        onInput={(e) => setKeywords(e.currentTarget.value)}
      />
      <h2>除外語</h2>
      <p class="note">ここに書いた語を含む発言は、キーワードを含んでいても、印を付けません。</p>
      <textarea
        class="field"
        rows={Math.max(next.stopwords.length + 1, 2)}
        value={stopwords ?? saved.stopwords.join('\n')}
        aria-label="除外語"
        autocapitalize="off"
        onInput={(e) => setStopwords(e.currentTarget.value)}
      />
      <button type="button" class="plain" disabled={busy || unchanged} onClick={() => run(save)}>
        保存する
      </button>
      {note && <p class="note">{note}</p>}
    </section>
  );
}
