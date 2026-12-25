package cmd

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"backupsync/internal/backup"
	"backupsync/internal/config"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Only delegate when the archive worker covers the full DB schedule.
func archiveCoversDB(cfg config.Config) bool {
	return cfg.Backups.DumpBefore && cfg.Backups.Interval > 0 &&
		cfg.Backups.Interval <= cfg.DB.Interval && cfg.DB.Path != "" &&
		pathInInputs(cfg.Backups.Inputs, cfg.DB.Path)
}

var dbCmd = &cobra.Command{
	Use:   "db",
	Short: "Creates PostgreSQL database dumps on a schedule",
	Run: func(cmd *cobra.Command, args []string) {
		cfg, err := loadConfig(cfgFile)
		if err != nil {
			panic(err)
		}

		if cfg.DB.Database == "" || cfg.DB.User == "" {
			panic("database and user must be configured in db section")
		}

		lgCfg := zap.NewProductionConfig()
		lgCfg.EncoderConfig.EncodeTime = zapcore.TimeEncoderOfLayout("2006-01-02 15:04:05")
		lg, _ := lgCfg.Build()
		defer lg.Sync()

		lg.Info("database backup worker started",
			zap.String("container", cfg.DB.ContainerName),
			zap.String("database", cfg.DB.Database),
			zap.Duration("interval", cfg.DB.Interval),
			zap.Int("retention_days", cfg.DB.RetentionDays))

		backuper := backup.NewDBackuper(lg, cfg.DB)

		interval := cfg.DB.Interval
		fallback := archiveCoversDB(cfg)
		grace := min(time.Minute, interval/4)
		if fallback {
			interval = max(grace, time.Second)
			lg.Info("backup owns scheduled dumps, db checks for overdue dumps", zap.Duration("poll", interval))
		}
		doBackup := func() {
			unlock, err := backuper.Lock()
			if err != nil {
				lg.Error("cannot lock dump directory", zap.Error(err))
				return
			}
			defer unlock()
			if fallback {
				fresh, err := backuper.HasRecentDump(time.Now(), cfg.DB.Interval+grace)
				if err != nil {
					lg.Error("cannot check last dump", zap.Error(err))
					return
				}
				if fresh {
					return
				}
				lg.Warn("scheduled dump overdue, running fallback")
			}
			if _, err := backuper.DumpAndCleanup(); err != nil {
				lg.Error("error creating database dump", zap.Error(err))
			}
		}

		if cfg.DB.Immediate && !fallback {
			doBackup()
		}

		if cfg.DB.Interval <= 0 {
			lg.Info("database backup finished (single run)")
			return
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

		go func() {
			<-sigCh
			lg.Info("finishing...")
			cancel()
		}()

		for {
			select {
			case <-ticker.C:
				doBackup()
			case <-ctx.Done():
				lg.Info("database backup worker stopped")
				return
			}
		}
	},
}

func init() {
	rootCmd.AddCommand(dbCmd)
}
