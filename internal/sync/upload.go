package sync

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/kothar/go-backblaze"
	"go.uber.org/zap"
)

// Avoid logging signed upload URLs and raw HTTP responses.
func uploadFailure(err error) (error, bool) {
	var api *backblaze.B2Error
	if errors.As(err, &api) {
		return fmt.Errorf("B2 HTTP %d", api.Status), !api.IsFatal() || api.Status == 429 || api.Code == "bad_auth_token"
	}
	var network net.Error
	if errors.As(err, &network) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return errors.New("B2 connection failure"), true
	}
	return fmt.Errorf("B2 upload failed (%T)", err), false
}

// B2 may commit a file even if the response never reaches us.
func (m *BackBlaze) uploaded(name, digest string, size int64) (bool, error) {
	list, err := m.bucket.ListFileNames(name, 1)
	if err != nil {
		safe, _ := uploadFailure(err)
		return false, fmt.Errorf("verify previous attempt: %w", safe)
	}
	if len(list.Files) == 0 || list.Files[0].Name != name {
		return false, nil
	}
	file := list.Files[0]
	if file.ContentLength != size || file.ContentSha1 != digest {
		return false, errors.New("remote size or checksum mismatch")
	}
	return true, nil
}

func (m *BackBlaze) upload(path string, sleep func(time.Duration)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	// B2 requires the SHA-1 of the request body.
	hash := sha1.New()
	size, err := io.Copy(hash, f)
	if err != nil {
		return err
	}
	if size == 0 {
		return errors.New("empty archive")
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	name := filepath.Base(path)
	const attempts = 3
	for attempt := 1; ; attempt++ {
		body := io.NewSectionReader(f, 0, size)
		result, err := m.bucket.UploadHashedFile(name, nil, body, digest, size)
		if err == nil {
			if result == nil || result.ContentSha1 != digest || result.ContentLength != size {
				return errors.New("invalid upload confirmation")
			}
			return nil
		}
		safe, retry := uploadFailure(err)
		if !retry {
			return safe
		}
		m.logger.Warn("transient upload error", zap.Int("attempt", attempt), zap.Error(safe))
		if attempt < attempts {
			sleep(time.Second << (attempt - 1))
		}
		found, checkErr := m.uploaded(name, digest, size)
		if checkErr != nil || found {
			return checkErr
		}
		if attempt == attempts {
			return safe
		}
	}
}
