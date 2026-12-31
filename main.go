package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"couple-diary/internal/store"
	"couple-diary/internal/web"
)

const usage = `Pemakaian:
  couple-diary                            jalankan server
  couple-diary backup <file-tujuan>       salin database secara konsisten
  couple-diary reset-password <username>  ganti password, dibaca dari stdin
  couple-diary healthcheck                cek server lokal (untuk Docker)`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "couple-diary:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	addr := env("ADDR", ":7090")
	if len(args) == 1 && args[0] == "healthcheck" {
		return healthcheck(addr)
	}

	valid := len(args) == 0 || len(args) == 2 && (args[0] == "backup" || args[0] == "reset-password")
	if !valid {
		return errors.New(usage)
	}

	st, err := store.Open(env("DB_PATH", "data/diary.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	if len(args) == 0 {
		return serve(ctx, addr, st)
	}
	if args[0] == "backup" {
		return st.Backup(ctx, args[1])
	}
	return resetPassword(ctx, st, args[1])
}

func serve(ctx context.Context, addr string, st *store.Store) error {
	loc, err := time.LoadLocation(env("APP_TZ", "Asia/Jakarta"))
	if err != nil {
		return err
	}
	handler, err := web.New(web.Config{
		SignupCode:     os.Getenv("SIGNUP_CODE"),
		ClientIPHeader: os.Getenv("CLIENT_IP_HEADER"),
		SecureCookies:  env("COOKIE_SECURE", "true") == "true",
		Location:       loc,
	}, st)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr: addr, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	go handler.RunReminders(ctx)

	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("server jalan", "addr", addr)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}

// Password dibaca dari stdin supaya tidak tertinggal di shell history atau daftar proses.
func resetPassword(ctx context.Context, st *store.Store, username string) error {
	user, err := st.UserByUsername(ctx, username)
	if err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, "Password baru: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return err
	}
	password := strings.TrimRight(line, "\r\n")
	if err := web.ValidatePassword(password); err != nil {
		return err
	}
	hash, err := web.HashPassword(password)
	if err != nil {
		return err
	}
	return st.UpdatePassword(ctx, user.ID, hash)
}

func healthcheck(addr string) error {
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
