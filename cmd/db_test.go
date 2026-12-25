package cmd

import (
	"testing"
	"time"

	"backupsync/internal/config"
)

func TestArchiveCoversDB(t *testing.T) {
	cfg := config.Config{DB: config.DB{Path: "/db/backups", Interval: 12 * time.Hour},
		Backups: config.Backups{DumpBefore: true, Interval: 12 * time.Hour, Inputs: []string{"/db"}}}
	if !archiveCoversDB(cfg) {
		t.Fatal("duplicate schedule")
	}
	for _, change := range []func(*config.Config){
		func(c *config.Config) { c.Backups.Interval = 0 },
		func(c *config.Config) { c.Backups.DumpBefore = false },
		func(c *config.Config) { c.DB.Interval = time.Hour },
		func(c *config.Config) { c.DB.Interval = 0 },
		func(c *config.Config) { c.DB.Path = "/db-copy" },
	} {
		v := cfg
		change(&v)
		if archiveCoversDB(v) {
			t.Fatal("standalone dump disabled")
		}
	}
}
