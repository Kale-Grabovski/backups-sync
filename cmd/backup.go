package cmd

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"backupsync/internal/backup"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

var backupCmd = &cobra.Command{
	Use:   "backup",
	Short: "Archives a list of folders to 7z on a schedule",
	Run: func(cmd *cobra.Command, args []string) {
		cfg, err := loadConfig(cfgFile)
		if err != nil {
			panic(err)
		}

		lgCfg := zap.NewProductionConfig()
		lgCfg.EncoderConfig.EncodeTime = zapcore.TimeEncoderOfLayout("2006-01-02 15:04:05")
		lg, _ := lgCfg.Build()
		defer lg.Sync()

		lg.Info("backup worker started", zap.Duration("interval", cfg.Backups.Interval))

		archiver := backup.NewArchiver(lg, cfg.Backups)

		var dumper *backup.DBackuper
		if cfg.Backups.DumpBefore {
			if cfg.DB.Database == "" || cfg.DB.User == "" || cfg.DB.ContainerName == "" {
				panic("backups.dump_before needs container_name, user and database in the db section")
			}
			if !pathInInputs(cfg.Backups.Inputs, cfg.DB.Path) {
				lg.Warn("dump_before: db.path is not inside backups.inputs, the dump will NOT land in the archive",
					zap.String("db_path", cfg.DB.Path))
			}
			dumper = backup.NewDBackuper(lg, cfg.DB)
		}

		doBackup := func() {
			if cfg.Backups.Before != "" {
				cmd := exec.Command("bash", "-c", cfg.Backups.Before)
				if out, err := cmd.CombinedOutput(); err != nil {
					lg.Error("BEFORE script failed", zap.String("output", string(out)), zap.Error(err))
				}
			}

			if cfg.Backups.After != "" {
				defer func() {
					cmd := exec.Command("bash", "-c", cfg.Backups.After)
					if out, err := cmd.CombinedOutput(); err != nil {
						lg.Error("AFTER script failed", zap.String("output", string(out)), zap.Error(err))
					}
				}()
			}

			// Keep cleanup and other dump writers out while 7z reads the inputs.
			if dumper != nil {
				unlock, err := dumper.Lock()
				if err != nil {
					lg.Error("cannot lock dump directory", zap.Error(err))
					return
				}
				defer unlock()
				if dumpPath, err := dumper.DumpAndCleanup(); err != nil {
					lg.Error("DUMP before archive failed, the archive carries an OLD dump", zap.Error(err))
				} else {
					lg.Info("fresh dump for the archive", zap.String("file", dumpPath))
				}
			}

			outPath, err := archiver.CreateArchive()
			if err != nil {
				lg.Error("error creating backup", zap.Error(err))
				return
			}
			lg.Info("backup done", zap.String("file", outPath))

			if cfg.Backups.RetentionDays > 0 {
				if err := archiver.CleanupOldArchives(); err != nil {
					lg.Error("error cleaning up old archives", zap.Error(err))
				}
			}
		}

		doBackup()

		if cfg.Backups.Interval <= 0 {
			lg.Info("backup finished (single run)")
			return
		}

		ticker := time.NewTicker(cfg.Backups.Interval)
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
				lg.Info("backup worker stopped")
				return
			}
		}
	},
}

// pathInInputs reports whether dir is one of the inputs or lies inside one.
func pathInInputs(inputs []string, dir string) bool {
	dir = filepath.Clean(dir)
	for _, in := range inputs {
		rel, err := filepath.Rel(filepath.Clean(in), dir)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func init() {
	rootCmd.AddCommand(backupCmd)
}
