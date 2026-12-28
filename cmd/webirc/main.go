// webirc は、Web から使う IRC クライアントのサーバ。
package main

import (
	"fmt"
	"os"
)

// version は、イメージを作るときに埋め込む。
var version = "dev"

func main() {
	fmt.Fprintln(os.Stdout, "webirc", version)
}
