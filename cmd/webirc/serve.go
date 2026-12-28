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

// healthcheck は、動いている webirc に問い合わせる。Docker の HEALTHCHECK から使う。
func healthcheck(configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(cfg.Web.Listen)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	client := http.Client{Timeout: 8 * time.Second} // サーバは、書き込めないことを 3 秒で判断する
	response, err := client.Get("http://" + net.JoinHostPort(host, port) + cfg.Web.BasePath + "healthz")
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
