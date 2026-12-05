package privatefile

import (
	"context"
	"fmt"
)

// Child opens one component relative to the held parent, so renaming or
// replacing an ancestor cannot redirect later preparation or reads.
func (d *Directory) Child(name string, create bool) (*Directory, error) {
	if err := fileName(name); err != nil {
		return nil, err
	}
	return d.child(name, create)
}

// PublishDirectory publishes a prepared direct child without replacing any
// target. check is called after acquiring the parent lock, immediately before
// publication. The caller owns staging cleanup after a failed publication.
func (d *Directory) PublishDirectory(ctx context.Context, source, target string, check func() error) error {
	if err := fileName(source); err != nil {
		return err
	}
	if err := fileName(target); err != nil {
		return err
	}
	if source == target || check == nil {
		return fmt.Errorf("目录发布需要独立目标与核验端口")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.publishChild(ctx, source, target, check)
}

// RemoveDirectory removes only this direct child using the held parent. Links
// inside are unlinked; the child itself must be a real directory or absent.
func (d *Directory) RemoveDirectory(ctx context.Context, name string) error {
	if err := fileName(name); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.removeChild(ctx, name)
}
