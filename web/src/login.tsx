// ログインの画面
import { useState } from 'preact/hooks';
import { call, loggedOut, reasonOf } from './api';

export function Login() {
  const [password, setPassword] = useState('');
  const [problem, setProblem] = useState('');
  const [busy, setBusy] = useState(false);
  const submit = async (e: Event) => {
    e.preventDefault();
    setBusy(true);
    try {
      await call('POST', 'login', { password });
      loggedOut.value = false;
    } catch (e) {
      setProblem(reasonOf(e));
      setBusy(false);
    }
  };
  return (
    <form class="login" onSubmit={submit}>
      <h1>{document.title}</h1>
      {/* パスワードを覚えるアプリが、どのログインかを見分けられるようにする */}
      <input type="text" name="username" autocomplete="username" value={document.title} hidden readOnly />
      <label>
        パスワード
        <input
          class="field"
          type="password"
          name="password"
          autocomplete="current-password"
          required
          value={password}
          onInput={(e) => setPassword(e.currentTarget.value)}
        />
      </label>
      {problem && <p class="notice">{problem}</p>}
      <button type="submit" class="main-button" disabled={busy}>
        ログイン
      </button>
    </form>
  );
}
