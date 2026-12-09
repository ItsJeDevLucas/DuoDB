// Command duodb-server runs the DuoDB server and its admin commands.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/ItsJeDevLucas/duodb/config"
	"github.com/ItsJeDevLucas/duodb/db"
	"github.com/ItsJeDevLucas/duodb/httpapi"
	"github.com/ItsJeDevLucas/duodb/mysqlserver"
	sqlx "github.com/ItsJeDevLucas/duodb/sql"
	"github.com/ItsJeDevLucas/duodb/storage"
	"github.com/ItsJeDevLucas/duodb/webui"
)

var version = "0.1.0-dev"

const usage = `DuoDB server: a lightweight SQL + document database.

Usage:
  duodb-server                              start the server (same as "serve")
  duodb-server serve [-config duodb.toml]   start the server
  duodb-server import [flags] <source-url>   copy a MySQL/MariaDB, PostgreSQL or
                                            MongoDB database into DuoDB
  duodb-server config check [file]          validate a config file
  duodb-server config defaults              print the default config as TOML
  duodb-server version
`

func main() {
	args := os.Args[1:]
	// started by double-clicking (no arguments): run the server, and keep the
	// window open on exit so the reason is readable
	doubleClicked := len(args) == 0 || launchedFromExplorer()
	if len(args) == 0 {
		args = []string{"serve"}
	}
	err := run(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "\nERROR:", err)
	}
	if doubleClicked {
		fmt.Fprintln(os.Stderr, "\nPress Enter to close this window.")
		bufio.NewReader(os.Stdin).ReadString('\n')
	}
	if err != nil {
		os.Exit(1)
	}
}

func run(args []string) error {
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version":
		fmt.Println("duodb-server", version)
		return nil
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		path := fs.String("config", "", "path to duodb.toml (optional)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return serve(*path)
	case "import":
		return importCmd(args[1:])
	case "config":
		if len(args) < 2 {
			break
		}
		switch args[1] {
		case "check":
			path := ""
			if len(args) > 2 {
				path = args[2]
			}
			if _, err := config.Load(path); err != nil {
				return err
			}
			fmt.Println("config OK")
			return nil
		case "defaults":
			return toml.NewEncoder(os.Stdout).Encode(config.Default())
		}
	}
	fmt.Print(usage)
	return fmt.Errorf("unknown command")
}

// findConfig returns the config path to use: the one given, else a duodb.toml
// next to the executable or in the working directory, else ""
func findConfig(path string) string {
	if path != "" {
		return path
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "duodb.toml"))
	}
	candidates = append(candidates, "duodb.toml")
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// baseDir is where relative paths in the config are resolved: the config file's
// folder, or the executable's folder when there is no config file
func baseDir(cfgPath string) string {
	if cfgPath != "" {
		if abs, err := filepath.Abs(cfgPath); err == nil {
			return filepath.Dir(abs)
		}
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return "."
}

// loadConfig finds and loads the config and makes the data dir absolute
func loadConfig(path string) (string, config.Config, error) {
	path = findConfig(path)
	cfg, err := config.Load(path)
	if err != nil {
		return path, cfg, err
	}
	if !cfg.Storage.InMemory && !filepath.IsAbs(cfg.Storage.Dir) {
		cfg.Storage.Dir = filepath.Join(baseDir(path), cfg.Storage.Dir)
	}
	return path, cfg, nil
}

func serve(path string) error {
	path, cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	cfgDesc := path
	if cfgDesc == "" {
		cfgDesc = "none found, using built-in defaults (put a duodb.toml next to the exe to change them)"
	}
	fmt.Printf("DuoDB server %s\n  config: %s\n  data:   %s\n\n", version, cfgDesc, cfg.Storage.Dir)
	var level slog.Level
	_ = level.UnmarshalText([]byte(cfg.Log.Level))
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	d, err := db.Open(cfg)
	if err != nil {
		if errors.Is(err, storage.ErrLocked) {
			return fmt.Errorf("%w\nIs another DuoDB server already running with this data folder?", err)
		}
		return err
	}
	defer d.Close()
	log.Info("database open", "dir", cfg.Storage.Dir, "in_memory", cfg.Storage.InMemory, "sync", cfg.Storage.Sync)
	// tables from before v0.4 get the indexes of their keys once
	if n, err := sqlx.SyncAllIndexes(d); err != nil {
		log.Warn("could not build table indexes", "err", err)
	} else if n > 0 {
		log.Info("built indexes", "tables", n)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mysqlOn := false
	if cfg.Server.MySQL.Enabled {
		mysqlOn = startMySQL(ctx, d, cfg, log)
	}
	if !cfg.Server.HTTP.Enabled {
		if !mysqlOn {
			return errors.New("no API is enabled; turn on server.http or server.mysql")
		}
		fmt.Print("Press Ctrl+C to stop.\n\n")
		<-ctx.Done()
		fmt.Println("DuoDB stopped cleanly.")
		return nil
	}
	if cfg.Server.HTTP.AuthToken == "" {
		log.Warn("HTTP API has no auth_token; only bind it to 127.0.0.1")
	}
	ln, err := net.Listen("tcp", cfg.Server.HTTP.Addr)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w (is another DuoDB server already running, or is the port in use? change server.http.addr in duodb.toml)", cfg.Server.HTTP.Addr, err)
	}
	srv := &http.Server{
		Addr:              cfg.Server.HTTP.Addr,
		Handler:           rootHandler(d, cfg),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("HTTP API listening", "addr", cfg.Server.HTTP.Addr)
	fmt.Printf("\nDuoDB is running. Connect with duodb.exe or duodb-gui.exe to http://%s\n", cfg.Server.HTTP.Addr)
	if cfg.Features.AdminPanel {
		fmt.Printf("Admin panel: %s\n", adminURL(cfg.Server.HTTP.Addr))
	}
	fmt.Print("Press Ctrl+C to stop.\n\n")

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = srv.Shutdown(sctx)
	if err == nil {
		fmt.Println("DuoDB stopped cleanly.")
	}
	return err
}

// startMySQL starts the MySQL-protocol server. A port that is taken is not
// fatal: the HTTP API still starts, and the log says how to fix it
func startMySQL(ctx context.Context, d *db.DB, cfg config.Config, log *slog.Logger) bool {
	mc := cfg.Server.MySQL
	ln, err := net.Listen("tcp", mc.Addr)
	if err != nil {
		log.Error("MySQL protocol not started: cannot listen; is MySQL/MariaDB still running on this port? Stop it or change server.mysql.addr in duodb.toml", "addr", mc.Addr, "err", err)
		return false
	}
	if mc.Password == "" {
		host, _, _ := net.SplitHostPort(mc.Addr)
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			log.Warn("MySQL protocol has no password and is reachable from other machines; set server.mysql.password", "addr", mc.Addr)
		}
	}
	srv := mysqlserver.New(d, mysqlserver.Config{Addr: mc.Addr, User: mc.User, Password: mc.Password}, log)
	go func() {
		if err := srv.Serve(ctx, ln); err != nil {
			log.Error("MySQL protocol stopped", "err", err)
		}
	}()
	log.Info("MySQL protocol listening", "addr", mc.Addr)
	user := mc.User
	if user == "" {
		user = "root"
	}
	fmt.Printf("SQL (oxmysql, HeidiSQL): mysql://%s@%s/duodb\n", user, mc.Addr)
	return true
}

// rootHandler serves the API at /v1/ and, when switched on, the admin panel at
// /admin/
func rootHandler(d *db.DB, cfg config.Config) http.Handler {
	api := httpapi.New(d, httpapi.Options{Token: cfg.Server.HTTP.AuthToken, Version: version, AllowImport: cfg.Features.Import})
	if !cfg.Features.AdminPanel {
		return api
	}
	mux := http.NewServeMux()
	mux.Handle("/v1/", api)
	mux.Handle("/admin/", http.StripPrefix("/admin", webui.Handler(api, webui.Options{
		Token: cfg.Server.HTTP.AuthToken, Version: version, AllowImport: cfg.Features.Import, Prefix: "/admin",
	})))
	mux.Handle("GET /{$}", http.RedirectHandler("/admin/", http.StatusFound))
	mux.Handle("GET /admin", http.RedirectHandler("/admin/", http.StatusMovedPermanently))
	return mux
}

// adminURL turns a listen address into a URL a browser can open.
func adminURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr + "/admin/"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/admin/"
}
