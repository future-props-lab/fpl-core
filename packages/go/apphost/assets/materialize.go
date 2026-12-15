package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"io"
	"os"
	"path/filepath"
)

// MaterializeOriginal is an explicit stopped-maintenance conversion. The
// caller supplies a reader authorized by the immutable original's provider.
func (s *Store) MaterializeOriginal(ctx context.Context, owner, id string, input io.Reader, expectedSHA string) (problem error) {
	original, err := s.Describe(ctx, owner, id)
	if err != nil {
		return err
	}
	if original.StorageVersion != ImportedStorageVersion || len(expectedSHA) != 64 {
		return fmt.Errorf("original conversion scope mismatch")
	}
	local := original
	local.StorageVersion = 2
	path, err := s.candidate(local)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if problem != nil {
			os.Remove(path)
		}
	}()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(input, original.ByteSize+1))
	syncErr := file.Sync()
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != original.ByteSize || hex.EncodeToString(hash.Sum(nil)) != expectedSHA {
		return fmt.Errorf("original content digest mismatch")
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := describe(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		if current != original {
			return fmt.Errorf("original metadata changed")
		}
		_, err = tx.ExecContext(ctx, "UPDATE visual_assets SET storage_version=2 WHERE id=? AND owner_user_id=? AND storage_version=3", id, owner)
		return err
	})
}
