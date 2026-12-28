package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

func loadFiles(source fs.FS, cfg config.Web) (*files, error) {
	f := &files{files: map[string]file{}}
	sum := sha256.New()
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
		kind := mime.TypeByExtension(path.Ext(name))
		if kind == "" {
			kind = "application/octet-stream"
		}
		cache := "no-cache" // 毎回、変わっていないかを確かめさせる
		if strings.HasPrefix(name, "assets/") {
			cache = "public, max-age=31536000, immutable" // 中身が変わると、名前も変わる
		}
		f.files[name] = file{data, kind, cache}
		return nil
	})
	if err != nil {
		return nil, err
	}
	f.version = hex.EncodeToString(sum.Sum(nil))[:12]
	if index, ok := f.files["index.html"]; ok {
		index.data = fillIn(index.data, cfg.AppName)
		f.files["index.html"] = index
	}
	return f, nil
}

// fillIn は、index.html のアプリ名を、設定の値に置き換える。
func fillIn(page []byte, appName string) []byte {
	return bytes.ReplaceAll(page, []byte("%APP_NAME%"), []byte(html.EscapeString(appName)))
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
