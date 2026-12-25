package backup

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"backupsync/internal/config"
	"go.uber.org/zap"
)

func TestDumpLock(t *testing.T) {
	dir := t.TempDir()
	db := NewDBackuper(zap.NewNop(), config.DB{Path: dir})
	unlock, err := db.Lock()
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != syscall.EWOULDBLOCK {
		t.Fatalf("not locked: %v", err)
	}
	unlock()
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
}
func TestFailedDumpPreservesLastGoodCopy(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(t.TempDir(), "docker")
	db := NewDBackuper(zap.NewNop(), config.DB{Path: dir, Database: "db", User: "user", ContainerName: "db", DockerPath: script, Prefix: "db_", KeepLast: 1})
	for i, body := range []string{"printf PGDMPtest", "printf partial; exit 1", "printf junk"} {
		if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		path, err := db.DumpAndCleanup()
		if (err == nil) != (i == 0) {
			t.Fatalf("dump %d err %v", i, err)
		}
		if i == 0 {
			st, err := os.Stat(path)
			if err != nil || st.Mode().Perm() != 0600 {
				t.Fatal("bad dump permissions")
			}
		}
		got := names(t, dir)
		if len(got) != 1 {
			t.Fatalf("unexpected files: %v", got)
		}
		for name := range got {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || string(data) != "PGDMPtest" {
				t.Fatal("previous dump lost")
			}
		}
	}
	now := time.Now()
	for _, offset := range []time.Duration{0, 12 * time.Hour, 12*time.Hour + 2*time.Minute} {
		fresh, err := db.HasRecentDump(now.Add(offset), 12*time.Hour+time.Minute)
		if err != nil || fresh != (offset <= 12*time.Hour) {
			t.Errorf("age %v: %v, %v", offset, fresh, err)
		}
	}
}

func TestPublishArchive(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "ready.7z")
	mock := filepath.Join(t.TempDir(), "fake7z")
	if err := os.WriteFile(mock, []byte("#!/bin/sh\nprintf partial > \"$8\"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	a := NewArchiver(zap.NewNop(), config.Backups{Output: dir, Path7z: mock})
	if err := a.publishArchive(out); err == nil {
		t.Fatal("failed archive published")
	}
	if len(names(t, dir)) != 0 {
		t.Fatal("stale archive")
	}
	seven, err := exec.LookPath("7z")
	if err != nil {
		t.Skip("7z not installed")
	}
	in := filepath.Join(t.TempDir(), "data.dump")
	if err := os.WriteFile(in, []byte("PGDMPtest"), 0600); err != nil {
		t.Fatal(err)
	}
	a.cfg.Path7z = seven
	a.cfg.Pwd = "example"
	a.cfg.Inputs = []string{in}
	if err := a.publishArchive(out); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); len(got) != 1 || !got["ready.7z"] {
		t.Fatalf("files %v", got)
	}
	data, err := exec.Command(seven, "x", "-so", "-pexample", out).Output()
	if err != nil || string(data) != "PGDMPtest" {
		t.Fatalf("extract failed: %v", err)
	}
}
