// サーバとやり取りするデータの形。internal/store、internal/chat、internal/web と合わせる

export type Kind =
  | 'privmsg'
  | 'notice'
  | 'action'
  | 'join'
  | 'part'
  | 'quit'
  | 'nick'
  | 'mode'
  | 'topic'
  | 'kick'
  | 'invite'
  | 'disconnect';

export interface Message {
  id: number; // 古い順に増える。取り込んだ過去ログは負の番号
  conv: number;
  time: number; // UNIX 時刻(ミリ秒)
  kind: Kind;
  nick: string;
  target?: string;
  body: string;
  self?: boolean;
  highlight?: boolean; // キーワードに一致した
}

export type Notify = 'all' | 'keyword' | 'none';

export interface Conversation {
  id: number;
  network: string;
  name: string;
  kind: 'channel' | 'query' | 'server';
  joined: boolean;
  problem?: string; // 参加できない理由
  topic?: string;
  topicBy?: string;
  topicAt?: number;
  members: number;
  unread: number;
  highlight: number;
  readId: number; // どこまで読んだか
  notify: Notify;
  order: number; // 設定ファイルに書いた順
  last?: Message;
}

/** 発言が、どの会話のものか。一覧に出ていない会話のこともある */
export type Source = Pick<Conversation, 'id' | 'network' | 'name' | 'kind'>;

/** いくつかの会話から集めた発言 */
export interface Found {
  messages: Message[]; // 新しい順
  more: boolean;
  convs: Record<number, Source>;
}

export interface Network {
  name: string;
  nick: string;
  state: 'connected' | 'connecting' | 'waiting';
  server?: string;
  reason?: string;
  retryAt?: number;
  serverId?: number; // サーバからのお知らせの会話
}

export interface Settings {
  keywords: string[];
  stopwords: string[];
  order: 'recent' | 'fixed';
}

export interface State {
  networks: Network[];
  conversations: Conversation[];
  settings: Settings;
  lastId: number;
  renumbered: number; // 発言の番号が変わった時刻(過去ログを取り込んだとき、写しから戻したとき)
  release: string;
  stream: string;
  version: string;
  device: number;
}

/** ログイン中の端末 */
export interface Session {
  id: number;
  device: string;
  created: number; // UNIX 時刻(ミリ秒)
  used: number; // 最後に使った時刻
}

export interface Member {
  nick: string;
  symbols: string; // 権限の記号(例: @)
  spoke: number; // 最後の発言の番号
}

export interface Page {
  messages: Message[];
  older: boolean;
  newer: boolean;
}

export interface SendResult {
  queued?: boolean;
  unsendable?: string[];
  open?: number;
  done?: boolean;
  rest?: string;
}
