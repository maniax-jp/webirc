// 設定の画面
import { useState } from 'preact/hooks';
import { call, loggedOut, reasonOf } from './api';
import { Head } from './ui';

export function Settings() {
  return (
    <>
      <Head title="設定" />
      <div class="page">
        <Logout />
      </div>
    </>
  );
}

function Logout() {
  const [problem, setProblem] = useState('');
  const logout = async () => {
    try {
      await call('POST', 'logout');
      loggedOut.value = true;
    } catch (e) {
      setProblem(reasonOf(e));
    }
  };
  return (
    <section>
      <h2>この端末</h2>
      {problem && <p class="notice">{problem}</p>}
      <button type="button" class="plain danger" onClick={logout}>
        ログアウト
      </button>
    </section>
  );
}
