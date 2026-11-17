package config

import (
	"flag"
	"os"
	"path/filepath"
)

type Config struct {
	Addr     string
	DataDir  string
	Username string
	Password string
}

func Load() Config {
	cfg := Config{
		Addr:     env("PANEL_ADDR", ":8080"),
		DataDir:  env("PANEL_DATA", "data"),
		Username: env("PANEL_USER", "admin"),
		Password: os.Getenv("PANEL_PASSWORD"),
	}
	flag.StringVar(&cfg.Addr, "addr", cfg.Addr, "监听地址")
	flag.StringVar(&cfg.DataDir, "data", cfg.DataDir, "数据目录")
	flag.Parse()
	cfg.DataDir = filepath.Clean(cfg.DataDir)
	return cfg
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
