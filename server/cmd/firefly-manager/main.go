package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"firefly/internal/config"
	"firefly/internal/manager"
)

func main() {
	configPath := flag.String("config", "", "path to config.json")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("Firefly Manager", config.Version)
		return
	}
	path := config.ResolvePath(*configPath)
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	cfg, err := config.Load(path)
	if err != nil {
		log.Fatalf("firefly-manager: load config %s: %v", path, err)
	}
	m, err := manager.New(cfg, path)
	if err != nil {
		log.Fatalf("firefly-manager: %v", err)
	}
	defer m.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := m.Run(ctx); err != nil {
		log.Fatalf("firefly-manager: %v", err)
	}
}
