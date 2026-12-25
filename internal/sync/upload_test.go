package sync

import (
	"backupsync/internal/config"
	"github.com/kothar/go-backblaze"
	"go.uber.org/zap"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeBucket struct {
	remote    []backblaze.FileStatus
	fail      error
	failures  int
	committed bool
	bodies    []string
	lists     int
	deletes   int
}

func (b *fakeBucket) ListFileNames(start string, limit int) (*backblaze.ListFilesResponse, error) {
	b.lists++
	return &backblaze.ListFilesResponse{Files: b.remote}, nil
}
func (b *fakeBucket) DeleteFileVersion(string, string) (*backblaze.FileStatus, error) {
	b.deletes++
	return nil, nil
}
func (b *fakeBucket) UploadHashedFile(name string, _ map[string]string, r io.Reader, digest string, size int64) (*backblaze.File, error) {
	body, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	b.bodies = append(b.bodies, string(body))
	f := backblaze.File{Name: name, ContentLength: size, ContentSha1: digest}
	if len(b.bodies) <= b.failures {
		if b.committed {
			b.remote = []backblaze.FileStatus{{File: f}}
		}
		return nil, b.fail
	}
	return &f, nil
}

func TestUploadRetries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example.7z")
	if err := os.WriteFile(path, []byte("archive data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		fail      error
		failures  int
		committed bool
		attempts  int
		wantErr   bool
	}{
		{"expired", &backblaze.B2Error{Status: 401, Code: "expired_auth_token"}, 1, false, 2, false},
		{"busy", &backblaze.B2Error{Status: 429}, 2, false, 3, false},
		{"unavailable", &backblaze.B2Error{Status: 503}, 5, false, 3, true},
		{"denied", &backblaze.B2Error{Status: 403, Message: "private detail"}, 1, false, 1, true},
		{"lost reply", io.ErrUnexpectedEOF, 1, true, 1, false},
		{"interrupted", io.EOF, 1, false, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &fakeBucket{fail: tc.fail, failures: tc.failures, committed: tc.committed}
			m := BackBlaze{bucket: b, logger: zap.NewNop()}
			err := m.upload(path, func(time.Duration) {})
			if (err != nil) != tc.wantErr || len(b.bodies) != tc.attempts {
				t.Fatalf("err %v, attempts %d", err, len(b.bodies))
			}
			if err != nil && strings.Contains(err.Error(), "private detail") {
				t.Fatal("raw response leaked")
			}
			for _, body := range b.bodies {
				if body != "archive data" {
					t.Fatal("partial retry")
				}
			}
		})
	}
}
func TestFailedUploadBlocksCleanup(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "example.7z"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	b := &fakeBucket{fail: &backblaze.B2Error{Status: 403}, failures: 1}
	m := BackBlaze{bucket: b, logger: zap.NewNop(), config: config.Backblaze{Path: filepath.Join(dir, "*.7z"), RetentionDays: 1}}
	if m.Run() == nil || b.lists != 1 || b.deletes != 0 {
		t.Fatal("failure ignored or cleanup started")
	}
	b.remote = []backblaze.FileStatus{{File: backblaze.File{Name: "example.7z", ContentLength: 2}}}
	if m.Run() == nil || b.lists != 2 || len(b.bodies) != 1 {
		t.Fatal("wrong remote size ignored or overwritten")
	}
}
