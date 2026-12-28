// テストの相手役。IRC サーバに直接つなぐ、小さなクライアント
import net from 'node:net';

export class Irc {
  readonly lines: string[] = [];
  private watchers: (() => void)[] = [];

  private constructor(
    readonly nick: string,
    private socket: net.Socket,
  ) {
    let rest = '';
    socket.setEncoding('utf8').on('data', (text: string) => {
      const parts = (rest + text).split('\r\n');
      rest = parts.pop() as string;
      for (const line of parts) {
        if (line.startsWith('PING ')) this.send(`PONG ${line.slice(5)}`);
        else this.lines.push(line);
      }
      for (const w of this.watchers) w();
    });
    socket.on('error', () => {});
  }

  static async connect(nick: string): Promise<Irc> {
    const socket = net.connect(6667, 'irc');
    const irc = new Irc(nick, socket);
    irc.send(`PASS ${process.env.IRC_PASSWORD}`, `NICK ${nick}`, `USER ${nick} 0 * :${nick}`);
    await irc.wait(/ (376|422) /);
    return irc;
  }

  send(...lines: string[]): void {
    for (const line of lines) this.socket.write(`${line}\r\n`);
  }

  say(target: string, ...texts: string[]): void {
    for (const text of texts) this.send(`PRIVMSG ${target} :${text}`);
  }

  /** たくさんの発言を送る。一度に流し込むと、サーバが受け手を切ってしまうので、少しずつ送る */
  async flood(target: string, texts: string[]): Promise<void> {
    for (let i = 0; i < texts.length; i += 100) {
      this.say(target, ...texts.slice(i, i + 100));
      this.send(`PING ${target}${i}`);
      await this.wait(new RegExp(` PONG .*${literal(`${target}${i}`)}$`), 10_000);
    }
  }

  async join(channel: string, key = ''): Promise<void> {
    this.send(`JOIN ${channel} ${key}`);
    await this.wait(new RegExp(` 366 \\S+ ${literal(channel)} `));
  }

  /** 条件に合う行が届くまで待つ。すでに届いた行も調べる */
  async wait(pattern: RegExp, ms = 5_000): Promise<string> {
    const deadline = Date.now() + ms;
    for (;;) {
      const found = this.lines.find((l) => pattern.test(l));
      if (found) return found;
      const left = deadline - Date.now();
      if (left <= 0) throw new Error(`${pattern} が届かない。最後の行: ${this.lines.slice(-5).join(' | ')}`);
      await new Promise<void>((resolve) => {
        const timer = setTimeout(done, left);
        const { watchers } = this;
        function done() {
          clearTimeout(timer);
          watchers.splice(watchers.indexOf(done), 1);
          resolve();
        }
        watchers.push(done);
      });
    }
  }

  /** target あての発言の本文を、届いた順に返す */
  heard(target: string): string[] {
    const mark = ` PRIVMSG ${target} :`;
    return this.lines.filter((l) => l.includes(mark)).map((l) => l.slice(l.indexOf(mark) + mark.length));
  }

  close(): void {
    this.socket.destroy();
  }
}

export const literal = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
