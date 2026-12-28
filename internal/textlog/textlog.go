// Package textlog は、日別のテキストログを読み書きする。形式とフォルダの名前は、tiarra の Log::Channel と同じ。
package textlog

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Private は、1 対 1 の発言と、サーバからの知らせを書くところ。
const Private = "priv"

// Log は、テキストログを置くフォルダ。
type Log struct{ dir string }

// New は、dir の下に書く Log を作る。フォルダは、書くときに作る。
func New(dir string) *Log { return &Log{dir} }

// Write は、channel(「#名前@ネットワーク」か Private)のその日のファイルに、1 行を書き足す。
func (l *Log) Write(channel, line string, at time.Time) error {
	at = at.Local()
	path := filepath.Join(l.dir, folder(channel), at.Format("2006.01.02")+".txt")
	f, err := open(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		f, err = open(path)
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(at.Format("15:04:05") + " " + line + "\n")
	return errors.Join(err, f.Close())
}

func open(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
}

// folder は、フォルダの名前を返す。使わないほうがよい記号は「=2f」のように書き、半角の英字は小文字にそろえる。
func folder(channel string) string {
	var b strings.Builder
	for i := range len(channel) {
		switch c := channel[i]; {
		case 'A' <= c && c <= 'Z':
			b.WriteByte(c + 'a' - 'A')
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9', c >= 0x80, strings.IndexByte("-_@#%!+&.", c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "=%02x", c)
		}
	}
	return b.String()
}
