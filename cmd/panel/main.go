package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"remotecontrol/internal/auth"
	"remotecontrol/internal/compose"
	"remotecontrol/internal/config"
	"remotecontrol/internal/dockerx"
	"remotecontrol/internal/server"
	"remotecontrol/internal/store"
	"remotecontrol/internal/systemx"
	"remotecontrol/internal/version"
)

func main() {
	cfg := config.Load()
	log.SetFlags(log.LstdFlags)
	log.Printf("时间校准：%s", systemx.EnsureHostClock(systemx.DefaultTimezone))
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()
	if err := ensureAdmin(cfg, st); err != nil {
		log.Fatalf("初始化管理员失败: %v", err)
	}
	au, err := auth.LoadSecret(filepath.Join(cfg.DataDir, "jwt.secret"))
	if err != nil {
		log.Fatalf("加载登录密钥失败: %v", err)
	}
	dk := dockerx.New()
	defer dk.Close()
	cp := compose.New(cfg.DataDir)
	engine := server.New(st, au, dk, cp, cfg.DataDir)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           engine,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		log.Printf("LitePanel %s 正在监听 %s", version.Version, cfg.Addr)
		log.Printf("数据目录 %s", cfg.DataDir)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("服务退出: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("关闭服务: %v", err)
	}
}

func ensureAdmin(cfg config.Config, st *store.Store) error {
	n, err := st.CountUsers()
	if err != nil {
		return err
	}
	hint := filepath.Join(cfg.DataDir, "initial-password")
	if n > 0 {
		if _, err := os.Stat(hint); err == nil {
			log.Printf("如果还未修改初始密码，请查看 %s", hint)
		}
		return nil
	}
	password := cfg.Password
	generated := false
	if password == "" {
		password, err = auth.RandomPassword(12)
		if err != nil {
			return err
		}
		generated = true
	}
	if len(password) < 6 {
		return errors.New("PANEL_PASSWORD 至少 6 位")
	}
	hash, err := auth.Hash(password)
	if err != nil {
		return err
	}
	if err := st.CreateUser(cfg.Username, hash); err != nil {
		return err
	}
	if generated {
		if err := os.WriteFile(hint, []byte(password+"\n"), 0o600); err != nil {
			return err
		}
		log.Printf("已创建管理员 %s，初始密码：%s", cfg.Username, password)
		log.Printf("密码已写入 %s，登录后请立即修改", hint)
		return nil
	}
	log.Printf("已创建管理员 %s，密码来自 PANEL_PASSWORD", cfg.Username)
	return nil
}
