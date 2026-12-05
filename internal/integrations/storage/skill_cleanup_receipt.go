package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const skillCleanupDirectory = ".go-skill-cleanups-v1"

type skillCleanupReceipt struct {
	Version          int    `json:"version"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expected_revision"`
	CreatedAt        string `json:"created_at"`
	State            string `json:"state"`
}

func cleanupName(id string, expected int64) string {
	sum := sha256.Sum256([]byte("skill-delete-v1\x00" + id + "\x00" + strconv.FormatInt(expected, 10)))
	return hex.EncodeToString(sum[:]) + ".json"
}
func decodeSkillCleanup(input io.Reader, id string, expected int64) (skillCleanupReceipt, error) {
	var out skillCleanupReceipt
	data, err := io.ReadAll(io.LimitReader(input, (8<<10)+1))
	if err != nil {
		return out, err
	}
	if len(data) > 8<<10 || json.Unmarshal(data, &out) != nil || out.Version != 1 || out.ID != id || out.ExpectedRevision != expected || out.CreatedAt == "" || (out.State != "pending" && out.State != "complete") {
		return out, fault.New(503, "skill_cleanup_corrupt", "Skill 清理回执不可读，未删除任何目录")
	}
	return out, nil
}
func (s *Store) readSkillCleanup(id string, expected int64) (*skillCleanupReceipt, error) {
	dir, err := privatefile.OpenDirectory(s.root, skillCleanupDirectory, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	file, err := dir.Open(cleanupName(id, expected), 8<<10)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	out, err := decodeSkillCleanup(file, id, expected)
	if err != nil {
		return nil, err
	}
	return &out, nil
}
func (s *Store) writeSkillCleanup(ctx context.Context, receipt skillCleanupReceipt) error {
	dir, err := privatefile.OpenDirectory(s.root, skillCleanupDirectory, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	_, err = dir.Replace(ctx, cleanupName(receipt.ID, receipt.ExpectedRevision), bytes.NewReader(raw), 8<<10, func(current *os.File) error {
		if current == nil {
			return nil
		}
		previous, err := decodeSkillCleanup(current, receipt.ID, receipt.ExpectedRevision)
		if err != nil {
			return err
		}
		if previous.CreatedAt != receipt.CreatedAt || (previous.State == "complete" && receipt.State != "complete") {
			return fault.New(409, "skill_cleanup_conflict", "Skill 清理回执已发生变化")
		}
		return nil
	})
	return err
}
