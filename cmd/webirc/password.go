package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/maniax-jp/webirc/internal/password"
)

const minPasswordLength = 8

// hashPassword は、パスワードを尋ねて、設定ファイルに書くハッシュを標準出力に出す。
// 端末から打つときは画面に出さず、パイプで渡されたときは 1 行目を読む。
func hashPassword() error {
	word, err := readPassword()
	if err != nil {
		return err
	}
	if utf8.RuneCountInString(word) < minPasswordLength {
		return fmt.Errorf("パスワードは %d 文字以上にしてください", minPasswordLength)
	}
	fmt.Println(password.Hash(word))
	return nil
}

func readPassword() (string, error) {
	stdin := int(os.Stdin.Fd())
	if !term.IsTerminal(stdin) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("パスワードを読み取れません")
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	ask := func(prompt string) (string, error) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(stdin)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	first, err := ask("パスワード: ")
	if err != nil {
		return "", err
	}
	second, err := ask("もう一度: ")
	if err != nil {
		return "", err
	}
	if first != second {
		return "", errors.New("2 回のパスワードが一致しません")
	}
	return first, nil
}
