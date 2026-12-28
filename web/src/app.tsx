// 画面の全体。狭い画面では 1 つずつ、広い画面では並べて出す
import { Keywords, Topics, Unread } from './across';
import { loggedOut } from './api';
import { ConversationPage } from './conversation';
import { wide, wider } from './device';
import { Join } from './join';
import { List } from './list';
import { Login } from './login';
import { Info, Members } from './members';
import { type Route, route } from './router';
import { Search } from './search';
import { Settings } from './settings';
import { alerts, conversations, ready } from './store';
import { lost } from './stream';

export function App() {
  if (loggedOut.value) return <Login />;
  // 端末に何も残っていなければ、次はログインの画面かもしれない。わかるまで、一覧の枠は出さない
  if (!ready.value) {
    return (
      <div class="app">
        <p class="empty">{lost.value ? 'サーバにつながりません' : '読み込んでいます…'}</p>
      </div>
    );
  }
  const r = route.value;
  const conv = r.page === 'conv' ? conversations.value.get(r.id) : undefined;
  return (
    <div class="app">
      <div class="notices">
        {lost.value && <p class="notice">サーバにつながりません。前回の内容を表示しています</p>}
        {alerts.value.map((text) => (
          <p key={text} class="notice ask">
            <span>{text}</span>
            <button
              type="button"
              onClick={() => {
                alerts.value = alerts.value.filter((t) => t !== text);
              }}
            >
              閉じる
            </button>
          </p>
        ))}
      </div>
      <div class="columns">
        {(wide.value || r.page === 'list') && <List />}
        {(wide.value || r.page !== 'list') && (
          <main class="main">
            <Page route={r} />
          </main>
        )}
        {wider.value && conv?.kind === 'channel' && (
          <aside class="members">
            <Members conv={conv} />
          </aside>
        )}
      </div>
    </div>
  );
}

function Page({ route: r }: { route: Route }) {
  switch (r.page) {
    case 'conv':
      return <ConversationPage id={r.id} message={r.message} />;
    case 'info':
      return <Info id={r.id} />;
    case 'keywords':
      return <Keywords />;
    case 'unread':
      return <Unread />;
    case 'topics':
      return <Topics />;
    case 'search':
      return <Search />;
    case 'join':
      return <Join />;
    case 'settings':
      return <Settings />;
    default:
      return <p class="empty">会話を選んでください</p>;
  }
}
