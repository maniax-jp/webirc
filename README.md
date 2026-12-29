# webirc

ブラウザから使う IRC クライアントです。サーバのコンテナが IRC につなぎ続けて発言を保存し、iPhone、Mac、Windows の画面から読み書きできます。1 つのコンテナを 1 人で使います。

![PC の画面。左に会話の一覧、中央に発言、右に参加者が並ぶ](.github/images/pc.png)

<table>
<tr>
<td><img src=".github/images/iphone-list.png" alt="iPhone の会話の一覧"></td>
<td><img src=".github/images/iphone-talk.png" alt="iPhone の会話の画面"></td>
<td><img src=".github/images/iphone-dense.png" alt="iPhone の会話の画面。高密度、ダーク"></td>
<td><img src=".github/images/iphone-search.png" alt="iPhone の検索の画面"></td>
</tr>
<tr>
<td align="center">一覧</td>
<td align="center">会話(標準)</td>
<td align="center">会話(高密度、ダーク)</td>
<td align="center">検索</td>
</tr>
</table>

余白と改行を詰めた「高密度」の表示も選べます。同じ大きさの画面に、より多くの発言が入ります。

![PC の画面。高密度、ダーク](.github/images/pc-dense.png)

画面の人物、チャンネル、会話は架空のものです。

## できること

- **つなぎっぱなし**: 複数の IRC ネットワークに同時につなぎ、切れたら自動でつなぎ直します。TLS と、UTF-8 / ISO-2022-JP に対応しています。
- **すべての発言を保存**: いくらでもさかのぼって読め、日本語の部分一致で検索できます。日別のテキストログも書き出します。
- **未読の管理**: どこまで読んだかを、すべての端末で共有します。全チャンネルの未読を、まとめて読むこともできます。
- **通知**: キーワードを含む発言と 1 対 1 の発言を、アプリを閉じていても知らせます。範囲は会話ごとに変えられます。
- **自動処理**: URL のタイトルの投稿、入ってきた人へのオペ権限の付与などを行います。それぞれ止められます。
- **tiarra からの移行**: 過去のログを取り込めます。

## 必要なもの

- Docker と Docker Compose が動く Linux サーバ。公開しているイメージは x86-64 用です。
- HTTPS で公開するためのリバースプロキシ(nginx など)。ログインと通知に HTTPS が必要です。
- iOS 18.4 以降の iPhone の Safari か、Mac / Windows の最新の Google Chrome

## 設置

### 1. ファイルを用意する

```bash
mkdir -p webirc/config webirc/data
cd webirc
curl -fsSLO https://raw.githubusercontent.com/maniax-jp/webirc/main/docker-compose.yml
curl -fsSL -o config/config.yaml https://raw.githubusercontent.com/maniax-jp/webirc/main/config.example.yaml
```

`data` には発言やログが入ります。`docker-compose.yml` の `user`(初期値は `1000:1000`)が書き込めるようにしてください。

### 2. パスワードを決める

```bash
docker compose run --rm webirc hash-password
```

ログイン用のパスワード(8 文字以上)を 2 回入力すると、`argon2id:` で始まる 1 行が出ます。それを `config/config.yaml` の `password_hash` に書きます。

### 3. 接続先を書く

`config/config.yaml` の `user` に nick を、`networks` に IRC サーバとチャンネルを書きます。各項目の意味は、ファイルの中に書いてあります。`#` で始まるチャンネル名は、必ず引用符で囲んでください。

見本では、URL のタイトルの投稿などの自動処理が有効です。使わないものは、`auto` で止めてください。

### 4. 起動する

```bash
docker compose up -d
docker compose ps
```

`(healthy)` と出れば動いています。出ないときは、`docker compose logs` に理由が出ています。

### 5. リバースプロキシにつなぐ

nginx の例です。パスは `config.yaml` の `base_path` に合わせます。

```nginx
location /webirc/ {
    proxy_pass http://127.0.0.1:8080/webirc/;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

通知を使うには、コンテナから `*.push.apple.com` と `fcm.googleapis.com` に HTTPS でつながる必要があります。

## 端末に入れる

| 端末 | 入れ方 |
|---|---|
| iPhone | Safari で開き、共有ボタンから「ホーム画面に追加」を選ぶ。追加したアイコンから開いて、ログインする |
| Mac / Windows | Chrome で開いてログインし、メニューの「キャスト、保存、共有」から「ページをアプリとしてインストール」を選ぶ |

次に、設定画面で「通知を受け取る」を押し、知らせてほしい語を「キーワード」に書きます。明るさ、表示の密度、ほかの人の入退室とモードの変更を出すかどうかも、設定画面で選べます。

## 操作

入力欄では、次の命令を使えます。`[ ]` の中は省けます。

| 命令 | 動作 |
|---|---|
| `/join #チャンネル [キー]` | 参加する |
| `/part [#チャンネル] [ひとこと]` | 退出する |
| `/msg 相手 [本文]` | 1 対 1 で話す |
| `/notice 相手 本文` | NOTICE を送る |
| `/me すること` | 動作を書く |
| `/nick 新しいnick` | nick を変える |
| `/topic [#チャンネル] [新しいトピック]` | トピックを見る、変える |
| `/whois nick` | 相手の情報を見る |
| `/invite nick [#チャンネル]` | 招待する |
| `/kick [#チャンネル] nick [理由]` | キックする |
| `/mode [対象] [変更]` | モードを見る、変える |
| `/away [理由]` | 離席にする。理由を省くと戻る |
| `/raw IRC の命令` | IRC の命令をそのまま送る |

`/` で始まる文を発言するときは、`//` で始めます。

PC では、次のキーも使えます。

| キー | 動作 |
|---|---|
| `Enter` / `Shift+Enter` | 送信 / 改行 |
| `Tab` | nick を補完する。続けて押すと次の候補 |
| `↑`(空の入力欄で) | 直前に送った文を出す |
| `Ctrl+K`(Mac は `⌘K`) | 検索と、会話の切り替え |
| `Alt+↑` / `Alt+↓` | 前後の会話に移る。`Shift` も押すと、未読のある会話だけをたどる |

iPhone では、nick の候補が入力欄の上に出ます。

## 運用

### 設定を変える

`config/config.yaml` を書き換えて、読み直させます。接続先などを変えたネットワークだけがつなぎ直します。`web` の項目を変えたときは、`docker compose restart` で起動し直してください。

```bash
docker compose kill -s SIGHUP webirc
```

### 更新する

```bash
docker compose pull
docker compose up -d
```

数秒間 IRC が切れて、つなぎ直します。発言とログインは、そのまま残ります。

### バックアップする

動かしたまま、`data/backup.db` に写しを作れます。

```bash
docker compose exec webirc /webirc backup /data/backup.db
```

写しには発言とログインの情報が入っているので、人に渡さないでください。日別のテキストログ(`data/log/`)は入りません。

戻すときは、webirc を止めてから置き換えます。

```bash
docker compose stop
cp data/backup.db data/webirc.db
rm -f data/webirc.db-wal data/webirc.db-shm
docker compose up -d
```

### tiarra のログを取り込む

`/path/to/tiarra/log` は、tiarra のログのフォルダに読み替えてください。tiarra のログは変更しません。

```bash
docker compose stop
docker compose run --rm -v /path/to/tiarra/log:/import:ro webirc import /import
docker compose up -d
```

### 2 つ動かす

フォルダを分け、`docker-compose.yml` の `container_name` と `ports`、`config.yaml` の `base_path` と `app_name` を変えます。

## 困ったとき

| 様子 | 見るところ |
|---|---|
| 起動しない | `docker compose logs`。設定の間違いなら、行番号と理由が出る |
| IRC につながらない | 設定画面の「接続の状況」に、理由が出る |
| 通知が来ない | 設定画面の「通知」に理由が出る。「試しに送る」でも確かめられる。iPhone では、ホーム画面のアイコンから開く |
| ログインできない | 5 回続けて間違えると、10 分間受け付けない。パスワードを忘れたら、設置の 2 をやり直して、起動し直す |

## 開発

サーバは Go、画面は TypeScript と Preact で書いています。Go 1.27、Node.js 26、Docker を使います。

```bash
make check   # 検査と、部品ごとのテスト
make image   # イメージを webirc:dev として作る
make e2e     # コンテナと本物のブラウザで動かす、通しのテスト
```

## ライセンス

[MIT](LICENSE)
