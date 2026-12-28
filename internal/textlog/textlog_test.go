package textlog

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func read(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		name, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(name)] = string(body)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// T46: 日本時間で日付が変わると、新しい日のファイルに書く。
func TestWrite(t *testing.T) {
	defer func(l *time.Location) { time.Local = l }(time.Local)
	time.Local = time.FixedZone("JST", 9*60*60)
	dir := filepath.Join(t.TempDir(), "log")
	log := New(dir)
	midnight := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC) // 日本では元日の 0 時
	for _, w := range []struct {
		channel, line string
		after         time.Duration
	}{
		{"#Test/A*B@Main", "一", -time.Second}, {"#test/a*b@main", "二", 0}, {Private, "三", 9 * time.Hour}, {"#Test/A*B@Main", "四", time.Hour},
	} {
		if err := log.Write(w.channel, w.line, midnight.Add(w.after)); err != nil {
			t.Fatal(err)
		}
	}
	got := read(t, dir)
	want := map[string]string{
		"#test=2fa=2ab@main/2026.12.31.txt": "23:59:59 一\n",
		"#test=2fa=2ab@main/2027.01.01.txt": "00:00:00 二\n01:00:00 四\n",
		"priv/2027.01.01.txt":               "09:00:00 三\n",
	}
	if len(got) != len(want) {
		t.Errorf("ファイル: %q", got)
	}
	for name, body := range want {
		if got[name] != body {
			t.Errorf("%s: %q, want %q", name, got[name], body)
		}
	}
}

func TestFolder(t *testing.T) {
	for channel, want := range map[string]string{
		"#雑談@main": "#雑談@main", "#ＡＢＣ@main": "#ＡＢＣ@main", "#100%_[x]@main": "#100%_=5bx=5d@main",
		"#../..@main": "#..=2f..@main", "#a b:c\\d|e~f^g`h{i}j\"k'l?m<n>o=p@main": "#a=20b=3ac=5cd=7ce=7ef=5eg=60h=7bi=7dj=22k=27l=3fm=3cn=3eo=3dp@main",
	} {
		if got := folder(channel); got != want {
			t.Errorf("%s: %s, want %s", channel, got, want)
		}
	}
}
