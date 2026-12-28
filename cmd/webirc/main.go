// webirc は、Web から使う IRC クライアントのサーバ。
package main

import (
	"fmt"
	"os"
)

// version は、イメージを作るときに埋め込む。
var version = "dev"

const usage = `使い方: webirc [命令]

命令:
  hash-password   ログイン用パスワードのハッシュを作る(設定ファイルの web.password_hash に書く)
  version         版を表示する
`

func main() {
	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	var err error
	switch command {
	case "hash-password":
		err = hashPassword()
	case "version":
		fmt.Println(version)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "webirc:", err)
		os.Exit(1)
	}
}
