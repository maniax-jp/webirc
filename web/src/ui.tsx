// いくつかの画面で使う小さな部品
import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { reasonOf } from './api';
import { wide } from './device';
import { parseBody, type Style } from './format';
import { back } from './router';
import { totals } from './store';

const shapes = {
  search: (
    <>
      <circle cx="11" cy="11" r="6.5" />
      <path d="M16 16l4.5 4.5" />
    </>
  ),
  plus: <path d="M12 5v14M5 12h14" />,
  settings: (
    <>
      <path d="M4 7h9M17 7h3M4 17h3M11 17h9" />
      <circle cx="15" cy="7" r="2.2" />
      <circle cx="9" cy="17" r="2.2" />
    </>
  ),
  back: <path d="M14.5 5.5L8 12l6.5 6.5" />,
  people: (
    <>
      <circle cx="9" cy="8.5" r="3.2" />
      <path d="M3 19c.6-3.4 2.9-5 6-5s5.4 1.6 6 5M16 5.6a3 3 0 010 5.8M17.5 14.4c2 .6 3.2 2.1 3.6 4.6" />
    </>
  ),
  send: <path d="M12 19V5.5M6 11l6-6 6 6" />,
  down: <path d="M12 5v13.5M6 13l6 6 6-6" />,
  close: <path d="M6 6l12 12M18 6L6 18" />,
  bell: <path d="M6 16.5V11a6 6 0 0112 0v5.5l1.5 2h-15zM10 21h4" />,
  mute: <path d="M6 16.5V11a6 6 0 0112 0v5.5l1.5 2h-15zM10 21h4M4 4l16 16" />,
};

export function Icon({ name, size = 23 }: { name: keyof typeof shapes; size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" aria-hidden="true">
      {shapes[name]}
    </svg>
  );
}

/** 名前や検索の語を打つ欄に付ける指定。iPhone が、勝手に大文字にしたり、直したりしないようにする */
export const exact = {
  autocapitalize: 'off',
  autocorrect: 'off',
  autocomplete: 'off',
  spellcheck: false,
} as const;

/** 行の全体を覆うリンク。行の中の URL は、この上に出して、別に押せるようにする */
export function Cover({ href, label }: { href: string; label: string }) {
  return (
    <a class="cover" href={href}>
      {label}
    </a>
  );
}

/** 件数。hit は、キーワードに一致したものが含まれることを示す */
export function Badge({ count, hit }: { count: number; hit?: boolean }) {
  if (!count) return null;
  return <span class={hit ? 'badge kw' : 'badge'}>{count > 999 ? '999+' : count}</span>;
}

/** 会話のほかの画面の見出し */
export function Head({
  title,
  sub,
  children,
}: {
  title: string;
  sub?: string;
  children?: ComponentChildren;
}) {
  return (
    <header class="head">
      <BackButton />
      <div class="title">
        <h1>{title}</h1>
        {sub && <span class="sub">{sub}</span>}
      </div>
      {children}
      {wide.value && (
        <button type="button" class="icon close" aria-label="閉じる" onClick={back}>
          <Icon name="close" size={18} />
        </button>
      )}
    </header>
  );
}

export function BackButton({ except = 0 }: { except?: number }) {
  const { unread, highlight } = totals.value;
  return (
    <button type="button" class="back" aria-label="戻る" onClick={back}>
      <Icon name="back" size={24} />
      <Badge count={unread - except} hit={highlight > 0} />
    </button>
  );
}

/** ボタンを押したときの処理を動かし、終わるまで押せなくする。結果や失敗の理由を返す */
export function useAction() {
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

const classes: [keyof Style, string][] = [
  ['bold', 'f-b'],
  ['italic', 'f-i'],
  ['underline', 'f-u'],
  ['strike', 'f-s'],
  ['mono', 'f-m'],
  ['reverse', 'f-r'],
];

/** 発言の本文。文字は必ず文字として表示し、HTML としては扱わない */
export function Body({ text, words }: { text: string; words?: string[] }) {
  return (
    <>
      {parseBody(text, words).map((p, i) => {
        const names = classes.filter(([name]) => p.style[name]).map(([, c]) => c);
        if (p.style.fg !== undefined) names.push(`fg${p.style.fg}`);
        if (p.style.bg !== undefined) names.push(`bg${p.style.bg}`);
        const style = names.length ? names.join(' ') : undefined;
        const inner = p.mark ? <mark>{p.text}</mark> : p.text;
        if (p.url) {
          return (
            <a key={i} class={style} href={p.url} target="_blank" rel="noopener noreferrer">
              {inner}
            </a>
          );
        }
        return style || p.mark ? (
          <span key={i} class={style}>
            {inner}
          </span>
        ) : (
          p.text
        );
      })}
    </>
  );
}
