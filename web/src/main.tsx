import './style.css';
import './across.css';
import './dense.css';
import { render } from 'preact';
import { App } from './app';
import { recall, wide } from './device';
import * as keys from './keys';
import * as offline from './offline';
import * as presence from './presence';
import * as push from './push';
import { go, route } from './router';
import { conversations } from './store';
import * as stream from './stream';
import * as update from './update';
import * as viewport from './viewport';

await offline.start();
viewport.start();
const root = document.getElementById('app');
if (root) render(<App />, root);
presence.start();
push.start();
update.start();
keys.start();
stream.run();

// 広い画面では、前に開いていた会話を最初から開いておく
const stop = conversations.subscribe((list) => {
  if (!list.size) return;
  queueMicrotask(() => stop());
  const last = recall('last', 0);
  if (wide.value && route.value.page === 'list')
    go(`#/c/${list.has(last) ? last : [...list.keys()][0]}`, true);
});
