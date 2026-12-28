// 入力欄
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { recall, remember, touch } from './device';
import { send } from './outbox';
import type { Conversation } from './types';
import { Icon } from './ui';

const manyLines = 6; // これ以上の行数は、送る前に確かめる

const countLines = (text: string) => text.split('\n').filter((l) => l.trim()).length;

/** 入力欄に文を入れる。会話の画面が開いているときだけ働く */
export let putBack: (text: string) => void = () => {};

export function Compose({ conv }: { conv: Conversation }) {
  const field = useRef<HTMLTextAreaElement>(null);
  const draft = `draft:${conv.id}`;
  const [text, setText] = useState(() => recall(draft, ''));
  const [confirming, setConfirming] = useState(false);

  const change = (next: string) => {
    setText(next);
    setConfirming(false);
    remember(draft, next); // 閉じても、書きかけの文が残る
  };

  // 行数に合わせて、欄の高さを変える
  useLayoutEffect(() => {
    const f = field.current;
    if (!f) return;
    f.style.height = 'auto';
    f.style.height = `${f.scrollHeight + f.offsetHeight - f.clientHeight}px`;
  }, [text]);

  useEffect(() => {
    if (!touch) field.current?.focus(); // iPhone では、キーボードが勝手に開かないようにする
    putBack = (lost) => {
      change(lost + (recall(draft, '') ? `\n${recall(draft, '')}` : ''));
      field.current?.focus();
    };
    return () => {
      putBack = () => {};
    };
  }, []);

  const submit = (sure = false) => {
    if (!text.trim()) return;
    if (!sure && !text.startsWith('/') && countLines(text) >= manyLines) {
      setConfirming(true);
      return;
    }
    send(conv.id, text.trimEnd());
    change('');
    field.current?.focus();
  };

  const keydown = (e: KeyboardEvent) => {
    // 日本語の変換を確定する Enter では送らない(Safari は確定した後に届くので、keyCode で見分ける)
    if (e.key !== 'Enter' || e.isComposing || e.keyCode === 229) return;
    if (touch || e.shiftKey) return; // 改行する
    e.preventDefault();
    submit();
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
      <textarea
        ref={field}
        class="field"
        rows={1}
        value={text}
        placeholder={touch ? '' : 'Enter で送信 / Shift+Enter で改行'}
        aria-label={`${conv.name} への発言`}
        enterkeyhint={touch ? 'enter' : 'send'}
        autocomplete="off"
        onInput={(e) => change(e.currentTarget.value)}
        onKeyDown={keydown}
      />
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
