// 入力欄
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { type Candidates, filled, findCandidates, others } from './complete';
import { recall, remember, touch } from './device';
import { nickColor } from './format';
import { isSpeech } from './log';
import { send } from './outbox';
import * as store from './store';
import type { Conversation } from './types';
import { Icon } from './ui';

const manyLines = 6; // これ以上の行数は、送る前に確かめる
const manyCandidates = 10;
const roomForHint = 30; // これより長い文を書いている間は、操作の説明を消して、欄を広く使う

const countLines = (text: string) => text.split('\n').filter((l) => l.trim()).length;

const draftOf = (conv: number) => `draft:${conv}`;
let refill: () => void = () => {}; // 開いている入力欄に、残してある文を出す

/** 送れなかった文を、書きかけの文の前に戻す。入力欄のない画面なら、次に会話を開いたときに出る */
export function putBack(conv: number, lost: string): void {
  const rest = recall(draftOf(conv), '');
  remember(draftOf(conv), rest ? `${lost}\n${rest}` : lost);
  refill();
}

const sent = new Map<number, string>(); // 会話ごとの、最後に送った文

/** 直前に送った文を返す。この画面から送っていなければ、読み込んである発言から探す。NOTICE は、自動で投稿したタイトル */
function lastSent(conv: number): string {
  const m = store.logOf(conv).value?.messages.findLast((m) => m.self && isSpeech(m) && m.kind !== 'notice');
  const line = m && (m.kind === 'action' ? `/me ${m.body}` : m.body.replace(/^\//, '//'));
  return sent.get(conv) ?? line ?? '';
}

export function Compose({ conv }: { conv: Conversation }) {
  const field = useRef<HTMLTextAreaElement>(null);
  const draft = draftOf(conv.id);
  const [text, setText] = useState(() => recall(draft, ''));
  const [confirming, setConfirming] = useState(false);
  const [caret, setCaret] = useState<number | null>(null); // ここまで打った nick の候補を、欄の上に出す
  // Tab で入れた候補。続けて押すと、次の候補に替える
  const cycle = useRef<(Candidates & { at: number; end: number; text: string }) | null>(null);

  const change = (next: string) => {
    setText(next);
    setConfirming(false);
    setCaret(null);
    remember(draft, next); // 閉じても、書きかけの文が残る
  };

  // 行数に合わせて、欄の高さを変える。スクロールバーは、上限に届いて、入りきらないときだけ出す。
  // 高さは整数でしか測れず、画面の倍率によっては 1 px 足りないので、いつも出せるようにしておくと、空の欄にも出る
  useLayoutEffect(() => {
    const f = field.current;
    if (!f) return;
    f.style.overflowY = 'hidden';
    f.style.height = 'auto';
    f.style.height = `${f.scrollHeight + f.offsetHeight - f.clientHeight}px`;
    if (f.scrollHeight <= f.clientHeight + 1) return;
    f.style.overflowY = 'auto';
    // 最後の行を打っている間は、行の下の端に合わせる。ブラウザに任せると、数 px 足りず、上に前の行の切れ端が見える
    if (f.selectionEnd === f.value.length) f.scrollTop = f.scrollHeight;
  }, [text]);

  /** start から end までを nick に置き換え、その後ろにカーソルを置く。その位置を返す */
  const fill = (start: number, end: number, nick: string): number => {
    const f = field.current as HTMLTextAreaElement;
    f.setRangeText(filled(f.value, start, end, nick), start, end, 'end');
    change(f.value);
    return f.selectionStart;
  };

  /** Tab を押したとき。書きかけの nick がなければ false を返す */
  const complete = (step: number): boolean => {
    const { value, selectionStart: here, selectionEnd } = field.current as HTMLTextAreaElement;
    if (here !== selectionEnd) return false;
    const before = cycle.current;
    const again = before?.text === value && before.end === here ? before : null;
    const target = again ?? findCandidates(value, here, others(conv));
    if (!target) return value.slice(0, here).trim() !== ''; // 書いている途中なら、欄から出さない
    const { start, found } = target;
    const at = again ? (again.at + step + found.length) % found.length : 0;
    const end = fill(start, here, found[at] as string);
    cycle.current = { start, found, at, end, text: field.current?.value ?? '' };
    return true;
  };

  /** 書きかけの nick に合う候補を、欄の上に出す */
  const offered = caret === null ? null : findCandidates(text, caret, others(conv));
  const offer = () => {
    if (touch) setCaret(field.current?.selectionStart ?? null);
  };

  // iOS は、触れた欄を見せようとしてページを押し上げ、画面全体が一瞬ずれる。押し上げないように頼んで、こちらで欄に入る。
  // 文が書いてあるときは、触れた位置にカーソルを置けるように、iOS に任せる
  const enter = (e: Event) => {
    if (!touch || text || document.activeElement === field.current) return;
    e.preventDefault();
    field.current?.focus({ preventScroll: true });
  };

  // 候補を押したときに、押した瞬間に消えて反応しなくなることがないように、少し待つ
  const hideOffered = () => {
    setTimeout(() => {
      if (document.activeElement !== field.current) setCaret(null);
    }, 300);
  };

  useEffect(() => {
    if (conv.kind === 'channel') store.refreshMembers(conv.id); // nick の補完に使う
    if (!touch) field.current?.focus(); // iPhone では、キーボードが勝手に開かないようにする
    refill = () => {
      change(recall(draft, ''));
      field.current?.focus();
    };
    return () => {
      refill = () => {};
    };
  }, []);

  const submit = (sure = false) => {
    if (!text.trim()) return;
    if (!sure && !text.startsWith('/') && countLines(text) >= manyLines) {
      setConfirming(true);
      return;
    }
    send(conv.id, text.trimEnd());
    sent.set(conv.id, text.trimEnd());
    change('');
    field.current?.focus();
  };

  const keydown = (e: KeyboardEvent) => {
    // 日本語の変換に使うキーには、手を出さない。確定する Enter では送らない
    // (Safari は確定した後に届くので、keyCode で見分ける)
    if (e.isComposing || e.keyCode === 229 || e.altKey || e.ctrlKey || e.metaKey) return;
    if (e.key === 'Tab' && complete(e.shiftKey ? -1 : 1)) {
      e.preventDefault();
    } else if (e.key === 'ArrowUp' && !text && lastSent(conv.id)) {
      e.preventDefault();
      change(lastSent(conv.id));
    } else if (e.key === 'Enter' && !touch && !e.shiftKey) {
      e.preventDefault();
      submit();
    }
  };

  return (
    <form
      class="compose"
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
    >
      {confirming && (
        <div class="ask">
          <span>{countLines(text)} 行を続けて送ります</span>
          <button type="button" onClick={() => submit(true)}>
            送る
          </button>
          <button type="button" onClick={() => setConfirming(false)}>
            やめる
          </button>
        </div>
      )}
      {offered && (
        <div class="offered">
          {offered.found.slice(0, manyCandidates).map((nick) => (
            <button
              key={nick}
              type="button"
              class={`n${nickColor(nick)}`}
              onPointerDown={(e) => e.preventDefault()} // 押しても、キーボードを閉じない
              onClick={() => {
                fill(offered.start, caret ?? 0, nick);
                field.current?.focus();
              }}
            >
              {nick}
            </button>
          ))}
        </div>
      )}
      <div class="field">
        <textarea
          ref={field}
          rows={1}
          value={text}
          aria-label={`${conv.name} への発言`}
          enterkeyhint={touch ? 'enter' : 'send'}
          autocomplete="off"
          onInput={(e) => {
            change(e.currentTarget.value);
            if (!e.isComposing) offer();
          }}
          onMouseDown={enter}
          onCompositionEnd={offer}
          onBlur={hideOffered}
          onKeyDown={keydown}
        />
        {!touch && text.length < roomForHint && !text.includes('\n') && (
          <small>Enter で送信 / Shift+Enter で改行</small>
        )}
      </div>
      <button
        type="submit"
        class="send"
        aria-label="送信"
        disabled={!text.trim()}
        onPointerDown={(e) => e.preventDefault()} // 押しても、キーボードを閉じない
      >
        <Icon name="send" size={21} />
      </button>
    </form>
  );
}
