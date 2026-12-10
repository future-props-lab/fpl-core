package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash/fnv"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

const MaxWorkFileBytes = 50 << 20

var generatedImageName = regexp.MustCompile(`^codex-[a-f0-9-]{36}-[a-f0-9]{20}\.(png|jpg|webp)$`)

func (s *Store) lockWorkspace(id string) func() {
	h := fnv.New64a()
	h.Write([]byte(id))
	mu := &s.files[h.Sum64()%uint64(len(s.files))]
	mu.Lock()
	return mu.Unlock
}
func workFilePath(id, kind, name string) (string, error) {
	relative, err := workspacePath(id)
	if err != nil {
		return "", err
	}
	if kind != "imports" && kind != "outputs" && kind != "scripts" {
		return "", invalidInput()
	}
	if name == "" || name == "." || name == ".." || len(name) > 255 || strings.ContainsAny(name, "/\\\x00\r\n") || strings.HasPrefix(name, ".amadeus-") || strings.HasPrefix(name, ".fpl-incoming-") {
		return "", invalidInput()
	}
	return relative + "/" + kind, nil
}
func fileFact(kind, name string, file *os.File) (protocol.AssistantWorkFile, error) {
	info, err := file.Stat()
	if err != nil {
		return protocol.AssistantWorkFile{}, err
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(file, MaxWorkFileBytes+1))
	if err != nil {
		return protocol.AssistantWorkFile{}, err
	}
	if n != info.Size() || n > MaxWorkFileBytes {
		return protocol.AssistantWorkFile{}, fault.New(409, "file_changed", "会话文件已改变或过大")
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return protocol.AssistantWorkFile{}, err
	}
	return protocol.AssistantWorkFile{Kind: kind, Name: name, Bytes: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}
func (r Records) FileList(ctx context.Context, id string) ([]protocol.AssistantWorkFile, error) {
	unlock := r.store.lockWorkspace(id)
	defer unlock()
	if _, err := r.get(ctx, r.store.db, id); err != nil {
		return nil, err
	}
	relative, err := workspacePath(id)
	if err != nil {
		return nil, err
	}
	out := []protocol.AssistantWorkFile{}
	for _, kind := range []string{"imports", "outputs", "scripts"} {
		d, err := privatefile.OpenDirectory(r.store.root, relative+"/"+kind, false)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fault.New(409, "unsafe_path", "会话目录无法安全读取")
		}
		names, err := d.Names()
		if err != nil {
			d.Close()
			return nil, err
		}
		sort.Strings(names)
		for _, name := range names {
			if strings.HasPrefix(name, ".amadeus-") || strings.HasPrefix(name, ".fpl-incoming-") {
				continue
			}
			if _, err = workFilePath(id, kind, name); err != nil {
				d.Close()
				return nil, err
			}
			f, err := d.Open(name, MaxWorkFileBytes)
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, privatefile.ErrNotRegular) {
				continue
			}
			if err != nil {
				d.Close()
				return nil, fault.New(409, "unsafe_path", "会话文件无法安全读取")
			}
			fact, e := fileFact(kind, name, f)
			f.Close()
			if e != nil {
				d.Close()
				return nil, e
			}
			out = append(out, fact)
			if len(out) == 200 {
				d.Close()
				return out, nil
			}
		}
		d.Close()
	}
	return out, nil
}
func (r Records) OpenFile(ctx context.Context, id, kind, name string) (*os.File, protocol.AssistantWorkFile, error) {
	unlock := r.store.lockWorkspace(id)
	defer unlock()
	var empty protocol.AssistantWorkFile
	if _, err := r.get(ctx, r.store.db, id); err != nil {
		return nil, empty, err
	}
	relative, err := workFilePath(id, kind, name)
	if err != nil {
		return nil, empty, err
	}
	d, err := privatefile.OpenDirectory(r.store.root, relative, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, empty, fault.New(404, "not_found", "会话文件不存在")
	}
	if err != nil {
		return nil, empty, fault.New(409, "unsafe_path", "会话目录无法安全读取")
	}
	defer d.Close()
	f, err := d.Open(name, MaxWorkFileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, empty, fault.New(404, "not_found", "会话文件不存在")
	}
	if err != nil {
		return nil, empty, fault.New(409, "unsafe_path", "会话文件无法安全读取")
	}
	fact, err := fileFact(kind, name, f)
	if err != nil {
		f.Close()
		return nil, empty, err
	}
	return f, fact, nil
}
func (r Records) WriteFile(ctx context.Context, id, kind, name string, input io.Reader, expected string) (protocol.AssistantWorkFile, error) {
	if e := r.requireWritableHistory(id); e != nil {
		return protocol.AssistantWorkFile{}, e
	}
	unlock := r.store.lockWorkspace(id)
	defer unlock()
	var empty protocol.AssistantWorkFile
	if _, err := r.get(ctx, r.store.db, id); err != nil {
		return empty, err
	}
	// Existing source files retain their original full names. A new import must
	// also fit the unchanged reference identity, "file:" + name (120 runes).
	if kind == "imports" && expected == "" && (utf8.RuneCountInString(name) > 115 || len(name) > 255) {
		return empty, fault.New(422, "attachment_name_too_long", "新附件文件名最多 115 个字符，且不能超过 255 字节；请重命名后重试")
	}
	relative, err := workFilePath(id, kind, name)
	if err != nil {
		return empty, err
	}
	if kind == "outputs" && generatedImageName.MatchString(name) {
		return empty, fault.New(409, "immutable_generated_image", "生成图片原件只读，请保存为新文件")
	}
	if err = r.authorizeMutation(ctx); err != nil {
		return empty, err
	}
	d, err := privatefile.OpenDirectory(r.store.root, relative, true)
	if err != nil {
		return empty, fault.New(409, "unsafe_path", "会话目录无法安全写入")
	}
	defer d.Close()
	h := sha256.New()
	n, err := d.Replace(ctx, name, io.TeeReader(input, h), MaxWorkFileBytes, func(prior *os.File) error {
		if _, err := r.get(ctx, r.store.db, id); err != nil {
			return err
		}
		if prior == nil {
			if expected != "" {
				return fault.New(409, "revision_conflict", "文件不存在，版本不匹配")
			}
		} else {
			fact, err := fileFact(kind, name, prior)
			if err != nil {
				return err
			}
			if expected != fact.SHA256 {
				return fault.New(409, "revision_conflict", "文件已更新")
			}
		}
		return r.authorizeMutation(ctx)
	})
	if n > MaxWorkFileBytes {
		return empty, fault.New(422, "file_too_large", "文件超过 50 MiB")
	}
	if err != nil {
		return empty, err
	}
	return protocol.AssistantWorkFile{Kind: kind, Name: name, Bytes: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}
