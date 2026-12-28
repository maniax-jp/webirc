package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/config"
)

// files は、ビルドした画面の部品を配る。
type files struct {
	version string // 部品の中身から作る版。1 つでも変わると変わる
	files   map[string]file
}

type file struct {
	data  []byte
	kind  string // Content-Type
	cache string // Cache-Control
}

// kinds は、OS の設定によって種類が変わる(または、わからない)ものを決めておく。
var kinds = map[string]string{
	".js": "text/javascript; charset=utf-8", ".svg": "image/svg+xml", ".webmanifest": "application/manifest+json",
}

func loadFiles(source fs.FS, cfg config.Web) (*files, error) {
	f := &files{files: map[string]file{}}
	names := []string{}
	sum := sha256.New()
	fmt.Fprintf(sum, "%q %q\n", cfg.AppName, cfg.BasePath) // 名前を変えたときも、画面を入れ替えさせる
	err := fs.WalkDir(source, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path.Base(name) == ".gitkeep" {
			return err
		}
		data, err := fs.ReadFile(source, name)
		if err != nil {
			return err
		}
		sum.Write([]byte(name))
		sum.Write(data)
		kind := kinds[path.Ext(name)]
		if kind == "" {
			kind = mime.TypeByExtension(path.Ext(name))
		}
		if kind == "" {
			kind = "application/octet-stream"
		}
		cache := "no-cache" // 毎回、変わっていないかを確かめさせる
		if strings.HasPrefix(name, "assets/") {
			cache = "public, max-age=31536000, immutable" // 中身が変わると、名前も変わる
		}
		f.files[name] = file{data, kind, cache}
		if name != "sw.js" {
			names = append(names, name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	f.version = hex.EncodeToString(sum.Sum(nil))[:12]

	// 端末に置く部品。index.html は、公開パスそのものとして開く
	for i, name := range names {
		if name == "index.html" {
			names[i] = "./"
		}
	}
	list, err := json.Marshal(names)
	if err != nil {
		return nil, err
	}
	f.fill("index.html", html.EscapeString, "%APP_NAME%", cfg.AppName, "%VERSION%", f.version)
	f.fill("manifest.webmanifest", jsonText, "%APP_NAME%", cfg.AppName, "%BASE_PATH%", cfg.BasePath)
	f.fill("sw.js", nil, "%VERSION%", f.version, "%FILES%", string(list))
	return f, nil
}

// fill は、部品の中の「%名前%」を、値に置き換える。escape は、値を、その形式の中に書ける形にする。
func (f *files) fill(name string, escape func(string) string, pairs ...string) {
	file, ok := f.files[name]
	if !ok {
		return
	}
	for i := 1; i < len(pairs) && escape != nil; i += 2 {
		pairs[i] = escape(pairs[i])
	}
	file.data = []byte(strings.NewReplacer(pairs...).Replace(string(file.data)))
	f.files[name] = file
}

// jsonText は、文字列を、JSON の「"」の内側に書ける形にする。
func jsonText(s string) string {
	quoted, _ := json.Marshal(s) // 文字列の変換は失敗しない
	return string(quoted[1 : len(quoted)-1])
}

var errNotBuilt = errors.New("画面がビルドされていません")

func (f *files) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Path
	if name == "" {
		name = "index.html"
	}
	file, ok := f.files[name]
	if !ok {
		if name == "index.html" {
			http.Error(w, errNotBuilt.Error(), http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256(file.data)
	h := w.Header()
	h.Set("Content-Type", file.kind)
	h.Set("Cache-Control", file.cache)
	h.Set("ETag", `"`+hex.EncodeToString(sum[:8])+`"`)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(file.data))
}
