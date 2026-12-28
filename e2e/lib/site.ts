// テストで使う部品: 端末、webirc の API、試験用のチャンネル、コンテナの操作
import { execFileSync } from 'node:child_process';
import {
  type APIRequestContext,
  type Browser,
  type BrowserContext,
  type BrowserContextOptions,
  test as base,
  chromium,
  devices,
  expect,
  type Page,
  webkit,
} from '@playwright/test';
import { Irc } from './irc.ts';
import { Line } from './line.ts';

export { expect };

export const site = 'https://web/webirc/';
export const otherSite = 'https://web/webirc2/';
export const password = 'tameshi-no-kagi';

const { defaultBrowserType: _, ...iphone } = devices['iPhone 15'] as (typeof devices)[string];
/** ホーム画面から開いたときの、iPhone の画面の大きさ */
export const phoneOptions: BrowserContextOptions = { ...iphone, viewport: { width: 393, height: 793 } };
export const pcOptions: BrowserContextOptions = { viewport: { width: 1280, height: 800 } };

/** docker の命令を実行する。services は compose.yml の名前 */
export function docker(command: string, ...services: string[]): string {
  const names = services.map((s) => `webirc-e2e-${s}-1`);
  return execFileSync('docker', [...command.split(' '), ...names], { encoding: 'utf8' });
}

/** この環境の docker compose を実行する。失敗したら、出力を付けて投げる */
export function compose(args: string[], env: Record<string, string> = {}): string {
  const where = [
    '--progress',
    'quiet',
    '--project-directory',
    process.env.HOST_DIR as string,
    '-f',
    'compose.yml',
  ];
  return execFileSync('docker', ['compose', ...where, ...args], {
    env: { ...process.env, ...env },
    encoding: 'utf8',
  });
}

/** コンテナを捨てて作り直し、動き出すまで待つ。データは残る */
export function recreate(service: string, env: Record<string, string> = {}): void {
  compose(['up', '-d', '--wait', '--force-recreate', '--no-deps', service], env);
}

/** webirc の API を直接呼ぶ */
export class Api {
  constructor(
    private request: APIRequestContext,
    private root = site,
  ) {}

  async call<T = unknown>(method: string, path: string, data?: unknown): Promise<T> {
    const response = await this.request.fetch(`${this.root}api/${path}`, { method, data });
    if (!response.ok()) throw new Error(`${method} ${path}: ${response.status()} ${await response.text()}`);
    return response.json();
  }

  async join(name: string, network = 'main'): Promise<number> {
    return (await this.call<{ id: number }>('POST', 'join', { network, name })).id;
  }

  /** 会話を、最後の発言まで既読にする */
  async read(conv: number): Promise<void> {
    const { messages } = await this.call<{ messages: { id: number }[] }>(
      'GET',
      `conversations/${conv}/messages`,
    );
    await this.call('POST', `conversations/${conv}/read`, { id: messages.at(-1)?.id });
  }

  /** 会話の未読がなくなるまで待つ */
  async untilRead(conv: number): Promise<void> {
    const unread = () => this.call<{ unread: { conv: number }[] }>('GET', 'unread');
    await expect.poll(async () => (await unread()).unread.some((u) => u.conv === conv)).toBe(false);
  }

  send(conv: number, text: string): Promise<unknown> {
    return this.call('POST', `conversations/${conv}/send`, { text, clientId: crypto.randomUUID() });
  }
}

export interface Room {
  name: string;
  id: number;
}

interface Tools {
  api: Api;
  second: Api; // 2 つめの webirc
  kuro: Irc; // 会話の相手
  room: Room; // webirc と kuro だけがいるチャンネル
  phone: Page; // iPhone(WebKit)
  pc: Page; // PC の Chrome
  open: (kind: 'phone' | 'pc', options?: BrowserContextOptions) => Promise<Page>; // 端末を増やす
  mistakes: string[]; // 画面で起きた、プログラムの誤り。残っていれば、テストを失敗にする
  line: Line; // 端末とサーバの間の回線。open に { proxy: line.proxy } を渡して使う
}

interface Shared {
  browsers: { phone: Browser; pc: Browser };
  session: Awaited<ReturnType<BrowserContext['storageState']>>; // ログインを済ませた状態
}

/** ほかのテストと重ならない名前を作る */
export const unique = (prefix: string) => prefix + crypto.randomUUID().slice(0, 8);

export const test = base.extend<Tools, Shared>({
  browsers: [
    async ({}, use) => {
      const [phone, pc] = await Promise.all([
        webkit.launch(),
        // 通知と画面のキャッシュは、ヘッドレス専用の版では動かない
        chromium.launch({ channel: 'chromium', args: ['--ignore-certificate-errors'] }),
      ]);
      await use({ phone, pc });
      await Promise.all([phone.close(), pc.close()]);
    },
    { scope: 'worker' },
  ],
  session: [
    async ({ playwright }, use) => {
      const request = await playwright.request.newContext({ ignoreHTTPSErrors: true });
      await request.post(`${site}api/login`, { data: { password } });
      // キーワードは全体の設定なので、どのテストでも同じものを使う
      const settings = { keywords: ['たろう'], stopwords: ['じろう'], order: 'recent' };
      await request.patch(`${site}api/settings`, { data: settings });
      await use(await request.storageState());
      await request.dispose();
    },
    { scope: 'worker' },
  ],
  api: async ({ playwright, session }, use) => {
    const request = await playwright.request.newContext({ ignoreHTTPSErrors: true, storageState: session });
    await use(new Api(request));
    await request.dispose();
  },
  kuro: async ({}, use) => {
    const kuro = await Irc.connect(unique('kuro'));
    await use(kuro);
    kuro.close();
  },
  second: async ({ playwright }, use) => {
    const request = await playwright.request.newContext({ ignoreHTTPSErrors: true });
    const second = new Api(request, otherSite);
    await second.call('POST', 'login', { password });
    await use(second);
    await request.dispose();
  },
  room: async ({ api, kuro }, use) => {
    const name = unique('#t');
    const id = await api.join(name);
    await kuro.join(name);
    await use({ name, id });
    await api.call('DELETE', `conversations/${id}`).catch(() => {});
  },
  mistakes: async ({}, use) => {
    const mistakes: string[] = [];
    await use(mistakes);
    expect(mistakes).toEqual([]);
  },
  open: async ({ browsers, session, mistakes }, use) => {
    const contexts: BrowserContext[] = [];
    await use(async (kind, options) => {
      const context = await browsers[kind].newContext({
        ...(kind === 'phone' ? phoneOptions : pcOptions),
        ignoreHTTPSErrors: true,
        storageState: session,
        ...options,
      });
      contexts.push(context);
      context.setDefaultTimeout(process.env.CI ? 40_000 : 8_000); // 押せないときに、テストの時間を使い切らない
      if (process.env.DENSE) {
        await context.addInitScript(() => {
          if (location.protocol === 'https:')
            localStorage[`webirc:${location.pathname}:look`] ??= '{"dense":true}';
        });
      }
      context.on('weberror', (e) => mistakes.push(String(e.error().stack ?? e.error())));
      context.on('console', (m) => {
        // 通信の失敗は、わざと起こすテストがある
        if (m.type() === 'error' && !/Failed to load resource|Service Worker/.test(m.text()))
          mistakes.push(m.text());
      });
      return context.newPage();
    });
    await Promise.all(contexts.map((c) => c.close()));
  },
  line: async ({}, use) => {
    const line = await Line.open();
    await use(line);
    line.close();
  },
  phone: async ({ open }, use) => use(await open('phone')),
  pc: async ({ open }, use) => use(await open('pc')),
});

/** 画面が隠れたことにする。Playwright には隠す方法がない */
export async function hide(page: Page, hidden: boolean): Promise<void> {
  await page.evaluate((hidden) => {
    Object.defineProperty(document, 'visibilityState', {
      configurable: true,
      get: () => (hidden ? 'hidden' : 'visible'),
    });
    document.dispatchEvent(new Event('visibilitychange'));
  }, hidden);
}

/** 会話の画面を開き、読み込まれるまで待つ */
export async function openRoom(page: Page, room: { id: number }): Promise<void> {
  await page.goto(`${site}#/c/${room.id}`);
  await page.locator('.log').waitFor();
}

/** 会話の画面に出ている、その本文の発言 */
export const said = (page: Page, text: string) => page.locator('.log p').getByText(text, { exact: true });

/**
 * 発言が、欄の見える範囲に出るまで待つ。速さを測るときに使う。
 * expect で待つと、調べる間隔が 1 秒まで延びていき、その分だけ遅く見える。ここでは、描かれるたびに調べる
 */
export const shown = (page: Page, text: string) =>
  page.waitForFunction((text) => {
    const found = [...document.querySelectorAll('.log p')].find((p) => p.textContent === text);
    const [inner, outer] = [found, found?.closest('.log')].map((e) => e?.getBoundingClientRect());
    return inner && outer && inner.bottom > outer.top && inner.top < outer.bottom;
  }, text);

/** 画面に出ている発言の本文を、上から順に返す */
export const texts = (page: Page) => page.locator('.log .m:not(.sys) p').allTextContents();

/** サーバに届いていることを確かめてから進むために、会話の最後の発言を待つ */
export async function arrived(api: Api, room: { id: number }, text: string): Promise<void> {
  const path = `conversations/${room.id}/messages?limit=1`;
  const last = async () => (await api.call<{ messages: { body: string }[] }>('GET', path)).messages[0]?.body;
  await expect.poll(last, { timeout: 15_000 }).toBe(text);
}
