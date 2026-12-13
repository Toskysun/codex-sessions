package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"codex-sessions/internal/store"
	"codex-sessions/internal/web"
)

func main() {
	if err := run(); err != nil {
		log.Print(err)
		showError(err)
		os.Exit(1)
	}
}

func run() error {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		home = filepath.Join(userHome, ".codex")
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	homeFlag := flag.String("home", home, "Codex directory (defaults to CODEX_HOME or ~/.codex)")
	dataFlag := flag.String("data", filepath.Join(configDir, "codex-sessions"), "application data directory")
	sqliteFlag := flag.String("sqlite-home", os.Getenv("CODEX_SQLITE_HOME"), "override Codex SQLite directory")
	portFlag := flag.Int("port", 0, "loopback port (0 selects a free port)")
	noBrowser := flag.Bool("no-browser", false, "headless local server for testing")
	webMode := flag.Bool("web", false, "open in a browser instead of the desktop window")
	flag.Parse()
	if !*noBrowser && !*webMode {
		if err := os.MkdirAll(*dataFlag, 0700); err != nil {
			return err
		}
		logFile, err := os.OpenFile(filepath.Join(*dataFlag, "app.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer logFile.Close()
		log.SetOutput(logFile)
	}
	s, err := store.New(*homeFlag, *dataFlag, *sqliteFlag)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *portFlag))
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	app, err := web.New(ctx, s, listener.Addr().String())
	if err != nil {
		return err
	}
	server := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	address := "http://" + listener.Addr().String() + "/#" + app.Token
	if *noBrowser || *webMode {
		fmt.Printf("Codex Sessions\n\nCodex: %s\nData: %s\n\n%s\n\nKeep this window open. Press Ctrl+C to quit.\n", s.Home, s.Data, address)
	}
	errCh := make(chan error, 1)
	go func() { errCh <- server.Serve(listener) }()
	if !*noBrowser && !*webMode {
		defer func() {
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdown)
			app.Wait()
		}()
		return runDesktop(address, s.Data, app.Wait)
	}
	if *webMode && !*noBrowser {
		if err := openBrowser(address); err != nil {
			return err
		}
	}
	select {
	case err := <-errCh:
		if err != http.ErrServerClosed {
			return err
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}
	app.Wait()
	return nil
}
