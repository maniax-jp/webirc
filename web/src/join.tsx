// チャンネルに参加するか、1 対 1 の会話を始める画面
import { useState } from 'preact/hooks';
import { call } from './api';
import { touch } from './device';
import { go } from './router';
import { networks } from './store';
import { Head, useAction } from './ui';

// 名前を打つ欄では、iPhone が勝手に大文字にしたり、直したりしないようにする
const exact = { autocapitalize: 'off', autocorrect: 'off', autocomplete: 'off', spellcheck: false } as const;

export function Join() {
  const { busy, note, run } = useAction();
  const [chosen, choose] = useState('');
  const network = chosen || networks.value[0]?.name;
  const [name, setName] = useState('');
  const [key, setKey] = useState('');
  const [nick, setNick] = useState('');
  const open = async (target: { name: string; key: string } | { nick: string }) => {
    const { id } = await call<{ id: number }>('POST', 'join', { network, ...target });
    go(`#/c/${id}`, true);
  };
  const join = (e: Event) => {
    e.preventDefault();
    const channel = /^[#&+!]/.test(name.trim()) ? name : `#${name.trim()}`; // 「#」は省いてもよい
    run(() => open({ name: channel, key }));
  };
  const talk = (e: Event) => {
    e.preventDefault();
    run(() => open({ nick }));
  };
  return (
    <>
      <Head title="チャンネルに参加" />
      <div class="page">
        {note && <p class="notice">{note}</p>}
        {networks.value.length > 1 && (
          <section>
            <label class="labeled">
              ネットワーク
              <select class="field" value={network} onChange={(e) => choose(e.currentTarget.value)}>
                {networks.value.map((n) => (
                  <option key={n.name} value={n.name}>
                    {n.name}
                  </option>
                ))}
              </select>
            </label>
          </section>
        )}
        <section>
          <form onSubmit={join}>
            <label class="labeled">
              チャンネル名
              <input
                class="field"
                {...exact}
                enterkeyhint="go"
                autofocus={!touch}
                placeholder="#"
                value={name}
                onInput={(e) => setName(e.currentTarget.value)}
              />
            </label>
            <label class="labeled">
              キー(必要なチャンネルだけ)
              <input
                class="field"
                {...exact}
                enterkeyhint="go"
                value={key}
                onInput={(e) => setKey(e.currentTarget.value)}
              />
            </label>
            <button type="submit" class="plain" disabled={busy || !name.trim()}>
              参加する
            </button>
            <p class="note">参加したチャンネルには、webirc を起動し直した後も入ります。</p>
          </form>
        </section>
        <section>
          <form onSubmit={talk}>
            <label class="labeled">
              1 対 1 で話す相手の nick
              <input
                class="field"
                {...exact}
                enterkeyhint="go"
                value={nick}
                onInput={(e) => setNick(e.currentTarget.value)}
              />
            </label>
            <button type="submit" class="plain" disabled={busy || !nick.trim()}>
              会話を始める
            </button>
          </form>
        </section>
      </div>
    </>
  );
}
