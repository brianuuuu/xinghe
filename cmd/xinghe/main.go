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
	"path/filepath"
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
	credential := server.RandomCredential()
	credentialPath := filepath.Join(*dataDir, "bootstrap.credential")
	if err = writeCredential(credentialPath, credential); err != nil {
		return err
	}
	log.Printf("bootstrap credential file: %s", credentialPath)
	components.executor.ContextForbiddenValues = []string{credential}
	cfg := server.Config{Hosts: []string{*addr, "127.0.0.1:5173"}, Origins: []string{"http://" + *addr, "http://127.0.0.1:5173"}, Sessions: boot.DB, Backups: backups, Flow: components.flow, Processes: components.processes, Executor: components.executor, Transactions: boot.DB, Outbox: boot.DB, Objects: objects, Exports: components.exports, DataDir: *dataDir, Probe: boot.Probe, BootstrapCredential: credential}
	components.server = server.New(cfg)
	srv := components.server
	components.start(background)
	components.startSSE(background)
	credential = ""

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

// Only the dedicated credential file is replaced, never runtime storage.
func writeCredential(path, credential string) error {
	if info, e := os.Lstat(path); e == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("credential destination is not a regular file")
		}
		if e = os.Remove(path); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	f, e := createCredentialFile(path)
	if e != nil {
		return e
	}
	_, e = f.WriteString(credential)
	e = errors.Join(e, f.Sync(), f.Close())
	return e
}
