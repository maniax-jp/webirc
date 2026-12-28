package password

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	encoded := Hash("ひみつの言葉 123")
	if strings.ContainsAny(encoded, "$ \"'") {
		t.Errorf("compose や Ansible で困る文字が入っている: %s", encoded)
	}
	if encoded == Hash("ひみつの言葉 123") {
		t.Error("同じパスワードから同じハッシュができている(ソルトが効いていない)")
	}
	for _, c := range []struct {
		password string
		want     bool
	}{
		{"ひみつの言葉 123", true},
		{"ひみつの言葉 124", false},
		{"", false},
	} {
		got, err := Verify(encoded, c.password)
		if err != nil || got != c.want {
			t.Errorf("Verify(%q) = %v, %v; want %v", c.password, got, err, c.want)
		}
	}
}

func TestBrokenHash(t *testing.T) {
	good := Hash("x")
	for _, encoded := range []string{
		"",
		"x",
		"argon2id:...",
		strings.TrimPrefix(good, "argon2id:"),
		good + ":x",
		good[:len(good)-4],
		strings.Replace(good, ":19456:", ":99999999:", 1), // メモリを使い切る値
		strings.Replace(good, ":2:1:", ":0:1:", 1),
	} {
		if Check(encoded) == nil {
			t.Errorf("間違ったハッシュを受け付けた: %q", encoded)
		}
		if ok, err := Verify(encoded, "x"); ok || err == nil {
			t.Errorf("Verify(%q) = %v, %v", encoded, ok, err)
		}
	}
}
