import './style.css';
import { render } from 'preact';
import { App } from './app';
import { recall, wide } from './device';
import * as presence from './presence';
import { go, route } from './router';
import { conversations } from './store';
import * as stream from './stream';

const root = document.getElementById('app');
if (root) render(<App />, root);
presence.start();
stream.run();

// 広い画面では、前に開いていた会話を最初から開いておく
const stop = conversations.subscribe((list) => {
  if (!list.size) return;
  queueMicrotask(() => stop());
  const last = recall('last', 0);
  if (wide.value && route.value.page === 'list')
    go(`#/c/${list.has(last) ? last : [...list.keys()][0]}`, true);
});
