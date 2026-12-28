// 設定の画面
import { useState } from 'preact/hooks';
import { call, ignore, loggedOut, reasonOf } from './api';
import * as push from './push';
import * as store from './store';
import { Head } from './ui';

export function Settings() {
  return (
    <>
      <Head title="設定" />
      <div class="page">
        <Notifications />
        <Keywords key={JSON.stringify(store.settings.value)} />
        <Logout />
      </div>
    </>
  );
}

/** ボタンを押したときの処理を動かし、終わるまで押せなくする。結果や失敗の理由を返す */
function useAction() {
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState('');
  const run = async (action: () => Promise<unknown>) => {
    setBusy(true);
    setNote('');
    try {
      const result = await action();
      if (typeof result === 'string') setNote(result);
    } catch (e) {
      setNote(reasonOf(e));
    }
    setBusy(false);
  };
  return { busy, note, run };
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
            通知を受け取る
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

const toList = (text: string) => [...new Set(text.split('\n').map((l) => l.trim()))].filter(Boolean);

function Keywords() {
  const { busy, note, run } = useAction();
  const saved = store.settings.value;
  const [keywords, setKeywords] = useState(saved.keywords.join('\n'));
  const [stopwords, setStopwords] = useState(saved.stopwords.join('\n'));
  const next = { ...saved, keywords: toList(keywords), stopwords: toList(stopwords) };
  const save = async () => {
    await call('PUT', 'settings', next);
    store.settings.value = next;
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
        value={keywords}
        aria-label="キーワード"
        autocapitalize="off"
        onInput={(e) => setKeywords(e.currentTarget.value)}
      />
      <h2>除外語</h2>
      <p class="note">ここに書いた語を含む発言は、キーワードを含んでいても、印を付けません。</p>
      <textarea
        class="field"
        rows={Math.max(next.stopwords.length + 1, 2)}
        value={stopwords}
        aria-label="除外語"
        autocapitalize="off"
        onInput={(e) => setStopwords(e.currentTarget.value)}
      />
      <button
        type="button"
        class="plain"
        disabled={busy || JSON.stringify(next) === JSON.stringify(saved)}
        onClick={() => run(save)}
      >
        保存する
      </button>
      {note && <p class="note">{note}</p>}
    </section>
  );
}

function Logout() {
  const { busy, note, run } = useAction();
  const logout = async () => {
    if (push.status.value === 'on') await push.disable().catch(ignore);
    await call('POST', 'logout');
    loggedOut.value = true;
  };
  return (
    <section>
      <h2>この端末</h2>
      <button type="button" class="plain danger" disabled={busy} onClick={() => run(logout)}>
        ログアウト
      </button>
      {note && <p class="note">{note}</p>}
    </section>
  );
}
