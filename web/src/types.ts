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
  stream: string;
  version: string;
  device: number;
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
