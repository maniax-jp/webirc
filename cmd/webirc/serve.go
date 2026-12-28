package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/maniax-jp/webirc/internal/chat"
	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/push"
	"github.com/maniax-jp/webirc/internal/textlog"
	"github.com/maniax-jp/webirc/internal/title"
	"github.com/maniax-jp/webirc/internal/web"
	frontend "github.com/maniax-jp/webirc/web"
)

// serve は、webirc を動かす。SIGTERM か SIGINT を受けると、IRC に QUIT を送ってから終わる。
func serve(configPath, dataDir string) error {
	reload := make(chan os.Signal, 1)
	signal.Notify(reload, syscall.SIGHUP) // 起動の途中で届いても、終わらないようにする
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	db, err := openDatabase(dataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	sender, err := push.New(db, &http.Client{}, log)
	if err != nil {
		return err
	}
	defer sender.Close()
	hub, err := chat.New(chat.Options{
		Config: cfg, Store: db, Version: version, Logger: log,
		Title: title.New().Title, Text: textlog.New(filepath.Join(dataDir, textFolder)),
	})
	if err != nil {
		return err
	}
	site, err := web.New(web.Options{Config: cfg.Web, Store: db, Hub: hub, Push: sender, Files: frontend.Files(), Logger: log})
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.Web.Listen)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	server := &http.Server{Handler: site.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if !errors.Is(err, http.ErrServerClosed) {
			failed <- err
			stop()
		}
	}()
	if err := announce(dataDir, cfg.Web); err != nil {
		return err
	}
	go func() {
		for range reload {
			cfg, err := config.Load(configPath)
			if err != nil {
				hub.Alert("設定を読み直せません。前の設定で動き続けます", err)
			} else if hub.Reload(cfg) == nil {
				log.Info("設定を読み直した")
			}
		}
	}()
	log.Info("起動した", "版", version, "待ち受け", cfg.Web.Listen, "公開パス", cfg.Web.BasePath)
	hub.Run(ctx) // 終わるときに、画面への配信も止まる
	log.Info("終了する")

	closing, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(closing); err != nil {
		server.Close()
	}
	select {
	case err := <-failed:
		return err
	default:
		return nil
	}
}

// announce は、動作確認の問い合わせ先を、healthcheck のために書いておく。
// 設定ファイルは、起動した後に書き換えられたり、間違いを含んだりすることがある。
func announce(dataDir string, web config.Web) error {
	host, port, err := net.SplitHostPort(web.Listen)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return os.WriteFile(filepath.Join(dataDir, healthName), []byte("http://"+net.JoinHostPort(host, port)+web.BasePath+"healthz"), 0o600)
}

// healthcheck は、動いている webirc に問い合わせる。Docker の HEALTHCHECK から使う。
func healthcheck(dataDir string) error {
	address, err := os.ReadFile(filepath.Join(dataDir, healthName))
	if err != nil {
		return fmt.Errorf("まだ起動していません: %w", err)
	}
	client := http.Client{Timeout: 8 * time.Second} // サーバは、書き込めないことを 3 秒で判断する
	response, err := client.Get(string(address))
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 1000))
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", response.Status, body)
	}
	return nil
}
