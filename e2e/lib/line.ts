// 端末とサーバの間の回線。固まらせたり切ったりして、電波の悪い場所を再現する。
// ブラウザのプロキシとして働き、暗号化された中身はそのまま通す
import http from 'node:http';
import net, { type AddressInfo } from 'node:net';
import type { Duplex } from 'node:stream';

interface Pair {
  phone: Duplex;
  server: net.Socket;
}

export class Line {
  private pairs = new Set<Pair>();
  private waiting = new Set<Duplex>();
  private mode: 'good' | 'stuck' | 'down' = 'good';
  private listener = http.createServer();

  static async open(): Promise<Line> {
    const line = new Line();
    line.listener.on('connect', (request, phone, head) => line.connect(request.url as string, phone, head));
    await new Promise<void>((resolve) => line.listener.listen(0, '127.0.0.1', resolve));
    return line;
  }

  /** ブラウザに渡すプロキシの指定 */
  get proxy() {
    return { server: `http://127.0.0.1:${(this.listener.address() as AddressInfo).port}` };
  }

  private connect(address: string, phone: Duplex, head: Buffer): void {
    phone.on('error', () => {});
    if (this.mode === 'down') {
      phone.destroy();
      return;
    }
    if (this.mode === 'stuck') {
      this.waiting.add(phone);
      return;
    }
    const [host, port] = address.split(':');
    const server = net.connect(Number(port), host);
    const pair = { phone, server };
    this.pairs.add(pair);
    const close = () => {
      this.pairs.delete(pair);
      phone.destroy();
      server.destroy();
    };
    server.on('error', close).on('close', close);
    phone.on('close', close);
    server.on('connect', () => {
      phone.write('HTTP/1.1 200 OK\r\n\r\n');
      server.write(head);
      phone.pipe(server).pipe(phone);
    });
  }

  /** いまの通信を固まらせる。新しくつなぐ通信には影響しない */
  freeze(): void {
    for (const { phone, server } of this.pairs) {
      phone.unpipe();
      server.unpipe();
      phone.pause();
      server.pause();
    }
  }

  /** 新しい通信も含めて、つながらないまま待たせる */
  stall(): void {
    this.mode = 'stuck';
    this.freeze();
  }

  /** 切る。新しくつなぐこともできない */
  cut(): void {
    this.mode = 'down';
    for (const { phone, server } of this.pairs) {
      phone.destroy();
      server.destroy();
    }
    for (const phone of this.waiting) phone.destroy();
    this.waiting.clear();
  }

  /** 新しい通信を、また通すようにする。固まった通信は、固まったままにする */
  restore(): void {
    this.mode = 'good';
  }

  close(): void {
    this.cut();
    this.listener.close();
  }
}
