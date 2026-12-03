package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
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
	host, _, err := net.SplitHostPort(*addr)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return fmt.Errorf("listen address must be an explicit loopback IP and port")
	}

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
	objects, err := store.NewObjectStore(*dataDir)
	if err != nil {
		return err
	}
	backups, err := store.NewBackupManager(boot.DB, *dataDir)
	if err != nil {
		return err
	}
	defer backups.Close()
	components, err := assemble(boot, objects, *dataDir)
	if err != nil {
		return err
	}
	background, cancelBackground := context.WithCancel(context.Background())
	defer func() { cancelBackground(); components.close() }()

	adminUser := strings.TrimSpace(os.Getenv("XINGHE_ADMIN_USER"))
	if adminUser == "" {
		adminUser = "admin"
	}
	adminPassword := os.Getenv("XINGHE_ADMIN_PASSWORD")
	if adminPassword == "" {
		adminPassword = "admin"
	}
	if len(adminPassword) >= 8 && adminPassword != adminUser {
		components.executor.ContextForbiddenValues = []string{adminPassword}
	}
	webPort := strings.TrimSpace(os.Getenv("XINGHE_WEB_PORT"))
	if webPort == "" {
		webPort = "8173"
	}
	webHost := "127.0.0.1:" + webPort
	cfg := server.Config{
		Hosts:         []string{*addr, webHost},
		Origins:       []string{"http://" + *addr, "http://" + webHost},
		Sessions:      boot.DB,
		Backups:       backups,
		Flow:          components.flow,
		Processes:     components.processes,
		Harnesses:     components.harnesses,
		Executor:      components.executor,
		Transactions:  boot.DB,
		Outbox:        boot.DB,
		Objects:       objects,
		Exports:       components.exports,
		DataDir:       *dataDir,
		Probe:         boot.Probe,
		AdminUsername: adminUser,
		AdminPassword: adminPassword,
	}
	components.server = server.New(cfg)
	srv := components.server
	components.start(background)
	components.startHarnesses(background)
	components.startSSE(background)
	adminPassword = ""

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
	log.Printf("xinghe server listening on http://%s (data=%s, user=%s)", *addr, *dataDir, adminUser)
	err = httpServer.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		<-stopped
		return nil
	}
	return err
}
