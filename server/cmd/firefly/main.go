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
	"firefly/internal/server"
	"firefly/internal/service"
)

func main() {
	configPath := flag.String("config", "", "path to config.json (defaults to ./config.json)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("Firefly Netdisk", config.Version)
		return
	}

	path := config.ResolvePath(*configPath)
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	cfg, err := config.Load(path)
	if err != nil {
		log.Fatalf("firefly: load config %s: %v", path, err)
	}

	run := func(ctx context.Context) error {
		srv, err := server.New(cfg, path)
		if err != nil {
			return err
		}
		err = srv.Run(ctx)
		srv.Shutdown()
		return err
	}

	if service.IsWindowsService() {
		if err := service.RunAsService(run); err != nil {
			log.Fatalf("firefly service: %v", err)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatalf("firefly: %v", err)
	}
}
