package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func businessDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value
}
func syncBusinessDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func checkBusinessSidecars(path string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		info, err := os.Lstat(path + suffix)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return fmt.Errorf("数据库旁文件类型或权限无效")
		}
	}
	return nil
}

func checkpointBusiness(ctx context.Context, path string) error {
	if err := checkBusinessSidecars(path); err != nil {
		return err
	}
	db, err := sqlite.Open(ctx, path, false)
	if err != nil {
		return fmt.Errorf("数据库无法检查点收束")
	}
	var busy, log, checkpointed int
	err = db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &checkpointed)
	closeErr := db.Close()
	if err != nil || closeErr != nil || busy != 0 || (log != 0 && log != -1) || (checkpointed != 0 && checkpointed != -1) {
		return fmt.Errorf("数据库仍有占用或 WAL 未完全收束")
	}
	if info, err := os.Lstat(path + "-wal"); err == nil && info.Size() != 0 {
		return fmt.Errorf("数据库仍有未收束 WAL")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// businessCopy streams only explicitly selected DB snapshots, never assets,
// configuration files or secret values. The source must remain the same regular
// private file throughout copying; all writes are fsynced before publication.
func businessCopy(ctx context.Context, source, target string, mode os.FileMode) (string, error) {
	if _, err := privatefile.CheckRoot(filepath.Dir(source)); err != nil {
		return "", err
	}
	if _, err := privatefile.CheckRoot(filepath.Dir(target)); err != nil {
		return "", err
	}
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("业务快照原件类型或权限无效")
	}
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return "", fmt.Errorf("业务快照原件发生替换")
	}
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return "", err
	}
	defer out.Close()
	hash := sha256.New()
	buffer := make([]byte, 128<<10)
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, readErr := in.Read(buffer)
		if n > 0 {
			written, err := io.MultiWriter(out, hash).Write(buffer[:n])
			if err != nil {
				return "", err
			}
			size += int64(written)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	current, err := os.Lstat(source)
	if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() || size != info.Size() || current.ModTime() != info.ModTime() {
		return "", fmt.Errorf("业务快照原件在读取中变化")
	}
	if err := out.Sync(); err != nil {
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if err := syncBusinessDirectory(filepath.Dir(target)); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func prepareBusinessBackups(ctx context.Context, root string, record *businessUpgrade) error {
	parent := filepath.Join(root, businessUpgradeBackups)
	if err := os.Mkdir(parent, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if _, err := privatefile.CheckRoot(parent); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(parent, "upgrade-")
	if err != nil {
		return err
	}
	record.ID = filepath.Base(dir)
	// Unreferenced partial snapshots deliberately remain private for inspection.
	// They are never adopted as successful receipts or removed on a later run.
	for i := range record.Databases {
		item := &record.Databases[i]
		source := filepath.Join(root, item.Service, "service.db")
		if err := checkpointBusiness(ctx, source); err != nil {
			return fmt.Errorf("业务数据库 %s 的检查点失败", item.Service)
		}
		digest, err := businessCopy(ctx, source, filepath.Join(dir, item.Service+".db"), 0600)
		if err != nil {
			return fmt.Errorf("业务数据库 %s 的私有备份失败", item.Service)
		}
		item.SHA256 = digest
	}
	for _, item := range record.Databases {
		if err := verifyBusinessBackup(ctx, root, record, item); err != nil {
			return fmt.Errorf("业务数据库 %s 的私有备份核验失败", item.Service)
		}
	}
	if err := privatefile.JSON(filepath.Join(dir, "manifest.json"), record); err != nil {
		return err
	}
	if err := syncBusinessDirectory(parent); err != nil {
		return err
	}
	return syncBusinessDirectory(root)
}

func verifyBusinessBackup(ctx context.Context, root string, record *businessUpgrade, item businessDatabase) error {
	path := filepath.Join(root, businessUpgradeBackups, record.ID, item.Service+".db")
	if _, err := privatefile.CheckRoot(filepath.Dir(path)); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("业务备份缺失或权限无效")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	closeErr := f.Close()
	if err != nil || closeErr != nil || hex.EncodeToString(hash.Sum(nil)) != item.SHA256 {
		return fmt.Errorf("业务备份摘要不一致")
	}
	db, err := sqlite.Open(ctx, path, true)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT position,service,version,checksum FROM _fpl_service_schema ORDER BY position")
	if err != nil {
		return err
	}
	index := 0
	for rows.Next() {
		var position int
		var service, id, checksum string
		if err := rows.Scan(&position, &service, &id, &checksum); err != nil || index >= len(item.Before) || position != index || service != item.Service || item.Before[index] != (businessMigration{id, checksum}) {
			rows.Close()
			return fmt.Errorf("业务备份注册清单不一致")
		}
		index++
	}
	err = rows.Err()
	rows.Close()
	if err != nil || index != len(item.Before) {
		return fmt.Errorf("业务备份注册清单不完整")
	}
	return checkBusinessIntegrity(ctx, db)
}

func rollbackBusiness(ctx context.Context, root string, record *businessUpgrade) error {
	// A failed completion acknowledgement may have published 'complete'. Re-fence
	// before the first rollback write. If this fails, no rollback is attempted.
	record.State = "applying"
	if err := privatefile.JSON(filepath.Join(root, businessUpgradeRecord), record); err != nil {
		return fmt.Errorf("业务升级恢复屏障未确认；保留现场")
	}
	// Check every backup before restoring any database, so one missing or altered
	// snapshot cannot silently yield a partially rolled-back runnable instance.
	for _, item := range record.Databases {
		if err := verifyBusinessBackup(ctx, root, record, item); err != nil {
			return fmt.Errorf("业务数据库 %s 的备份不可恢复；升级仍被阻塞", item.Service)
		}
	}
	for _, item := range record.Databases {
		if err := restoreBusinessBackup(ctx, root, record, item); err != nil {
			return fmt.Errorf("业务数据库 %s 回滚未确认；升级仍被阻塞", item.Service)
		}
	}
	record.State = "rolled-back"
	if err := privatefile.JSON(filepath.Join(root, businessUpgradeRecord), record); err != nil {
		return fmt.Errorf("业务数据库已恢复，回滚回执尚未确认")
	}
	return nil
}

func restoreBusinessBackup(ctx context.Context, root string, record *businessUpgrade, item businessDatabase) error {
	path := filepath.Join(root, item.Service, "service.db")
	if _, err := privatefile.CheckRoot(filepath.Dir(path)); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || uint32(info.Mode().Perm()) != item.Mode {
		return fmt.Errorf("原数据库缺失、替换或权限已变化")
	}
	if err := checkBusinessSidecars(path); err != nil {
		return err
	}
	// Originals may contain a hot journal after a killed process. The complete,
	// checksummed pre-upgrade DB is authoritative during this explicit rollback.
	// All connections are closed and the provider lifecycle lock remains held.
	temp, err := os.CreateTemp(filepath.Dir(path), ".business-restore-")
	if err != nil {
		return err
	}
	temporary := temp.Name()
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Remove(temporary); err != nil {
		return err
	}
	defer os.Remove(temporary)
	digest, err := businessCopy(ctx, filepath.Join(root, businessUpgradeBackups, record.ID, item.Service+".db"), temporary, os.FileMode(item.Mode))
	if err != nil || digest != item.SHA256 {
		return fmt.Errorf("恢复副本未核实")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	return syncBusinessDirectory(filepath.Dir(path))
}
