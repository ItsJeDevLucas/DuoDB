package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ItsJeDevLucas/duodb/db"
	"github.com/ItsJeDevLucas/duodb/importer"
	"github.com/ItsJeDevLucas/duodb/storage"
)

const importUsage = `Copy a whole database into DuoDB in one go.

Usage:
  duodb-server import [flags] <source-url>

Sources:
  mysql://user:pass@127.0.0.1:3306/es_extended      (MySQL and MariaDB)
  mariadb://user:pass@127.0.0.1:3306/es_extended
  postgres://user:pass@127.0.0.1:5432/mydb
  mongodb://user:pass@127.0.0.1:27017/mydb

Every table (or Mongo collection) becomes a DuoDB collection. The primary key
becomes the document _id. Run it while the DuoDB server is stopped, or use the
import screen in duodb-gui / the admin panel while it runs.

Flags:
`

func importCmd(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), importUsage)
		fs.PrintDefaults()
	}
	cfgPath := fs.String("config", "", "path to duodb.toml (optional)")
	tables := fs.String("tables", "", "comma-separated tables to import (default: all)")
	prefix := fs.String("prefix", "", "text to put before every collection name")
	replace := fs.Bool("replace", false, "empty each target collection before importing")
	noJSON := fs.Bool("keep-json-text", false, "keep text columns that hold JSON as plain strings")
	list := fs.Bool("list", false, "only list the tables in the source, import nothing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("give exactly one source URL")
	}
	source := fs.Arg(0)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Printf("Connecting to %s\n", importer.Redact(source))
	src, err := importer.Open(ctx, source)
	if err != nil {
		return err
	}
	defer src.Close()
	all, err := src.Tables(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("%s database %q: %d tables\n", src.Kind(), src.Database(), len(all))
	if *list {
		for _, t := range all {
			fmt.Printf("  %-40s %10d rows  -> %s\n", t.Name, t.Rows, importer.CollectionName(*prefix, t.Name))
		}
		return nil
	}

	_, cfg, err := loadConfig(*cfgPath)
	if err != nil {
		return err
	}
	d, err := db.Open(cfg)
	if err != nil {
		if errors.Is(err, storage.ErrLocked) {
			return fmt.Errorf("%w\nStop the DuoDB server first, or import from duodb-gui / the admin panel while it runs", err)
		}
		return err
	}
	defer d.Close()
	fmt.Printf("Importing into %s\n\n", cfg.Storage.Dir)

	opts := importer.Options{Prefix: *prefix, Replace: *replace, ParseJSONText: !*noJSON}
	if *tables != "" {
		for _, t := range strings.Split(*tables, ",") {
			if t = strings.TrimSpace(t); t != "" {
				opts.Tables = append(opts.Tables, t)
			}
		}
	}
	start := time.Now()
	last := time.Time{}
	sum, err := importer.Run(ctx, d, src, opts, func(p importer.Progress) {
		if p.Finished {
			fmt.Printf("\r  %-40s %10d docs  done      \n", p.Collection, p.Done)
			return
		}
		if time.Since(last) > 200*time.Millisecond {
			last = time.Now()
			fmt.Printf("\r  %-40s %10d / %d", p.Collection, p.Done, p.Total)
		}
	})
	if err != nil {
		return fmt.Errorf("import stopped: %w", err)
	}
	fmt.Printf("\nImported %d documents into %d collections in %s.\n", sum.Documents, sum.Tables, time.Since(start).Round(time.Millisecond))
	return nil
}
