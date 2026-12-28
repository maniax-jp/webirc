// webirc は、Web から使う IRC クライアントのサーバ。
package main

import (
	"flag"
	"fmt"
	"os"
)

// version は、イメージを作るときに埋め込む。
var version = "dev"

const usage = `使い方: webirc [-config ファイル] [-data フォルダ] [命令]

命令(省くと、サーバとして動く):
  hash-password   ログイン用パスワードのハッシュを作る(設定ファイルの web.password_hash に書く)
  healthcheck     動いているサーバが正常かを調べる
  import フォルダ tiarra のログを取り込む(サーバを止めてから使う)
  backup ファイル データベースの写しを作る(サーバが動いていてもよい)
  compare フォルダ [開始日]
                  tiarra のログと webirc のログを比べる(並べて動かしている間に使う)
  version         版を表示する
`

func main() {
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	configPath := flag.String("config", "/config/config.yaml", "")
	dataDir := flag.String("data", "/data", "")
	flag.Parse()
	var err error
	switch command := flag.Arg(0); command {
	case "", "serve":
		err = serve(*configPath, *dataDir)
	case "hash-password":
		err = hashPassword()
	case "healthcheck":
		err = healthcheck(*dataDir)
	case "import":
		err = importLogs(*configPath, *dataDir, flag.Args()[1:])
	case "backup":
		err = backup(*dataDir, flag.Args()[1:])
	case "compare":
		err = compareLogs(*dataDir, flag.Args()[1:])
	case "version":
		fmt.Println(version)
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "webirc:", err)
		os.Exit(1)
	}
}
