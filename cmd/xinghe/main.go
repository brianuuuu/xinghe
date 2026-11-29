package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/brianuuuu/xinghe/internal/server"
	"github.com/brianuuuu/xinghe/internal/store"
)

func main() {
	if err := run(); err != nil {
		log.Printf("xinghe stopped: %v", err)
		os.Exit(1)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:8787", "HTTP listen address (default loopback)")
	dataDir := flag.String("data", ".xinghe", "Runtime data directory (SQLite, objects, exports, drafts, logs, backups)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	boot, err := store.Bootstrap(ctx, store.BootstrapOptions{DataDir: *dataDir})
	if err != nil {
		return err
	}
	defer func() {
		if err := boot.Close(); err != nil {
			log.Printf("close storage: %v", err)
		}
	}()
	log.Printf("xinghe initialized: service_generation=%d SQLiteVersion=%s", boot.ServiceGeneration, boot.Probe.SQLiteVersion)
	srv := server.New(server.Config{Addr: *addr, DataDir: *dataDir})
	httpServer := &http.Server{Addr: *addr, Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second}
	stopped := make(chan struct{})
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
		case <-done:
			return
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			_ = httpServer.Close()
		}
	}()
	log.Printf("xinghe server listening on http://%s (data=%s)", *addr, *dataDir)
	err = httpServer.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		<-stopped
		return nil
	}
	return err
}
