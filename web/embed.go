// Package frontend は、ビルドした画面の部品を実行ファイルに埋め込む。
package frontend

import (
	"embed"
	"io/fs"
)

// 画面をビルドしていなくてもコンパイルできるように、dist には .gitkeep を置いてある。
//
//go:embed all:dist
var dist embed.FS

// Files は、画面の部品(index.html、JavaScript、CSS、アイコン)を返す。
func Files() fs.FS {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // 埋め込むフォルダ名を間違えたときだけ起きる
	}
	return files
}
