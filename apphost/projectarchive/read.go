package projectarchive

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"path"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/zipguard"
)

type Archive struct {
	Manifest     Manifest
	Project      json.RawMessage
	files        map[string]*zip.File
	descriptions map[string]Asset
}

// Open checks the whole inventory before returning any member. It does not
// extract archive paths, create business state or publish asset metadata.
func Open(ctx context.Context, input io.ReaderAt, size int64, expected string, limits Limits) (*Archive, error) {
	if !application(expected) || limits.Bytes < 1 || limits.Files < 2 {
		return nil, invalid("项目快照范围无效")
	}
	entries, err := zipguard.Open(input, size, zipguard.Limits{Entries: limits.Files, ArchiveBytes: limits.Bytes, ExpandedBytes: limits.Bytes})
	if err != nil {
		return nil, err
	}
	normalized := map[string]*zip.File{}
	for name, file := range entries {
		if file.FileInfo().IsDir() {
			continue
		}
		key := textutil.Fold(path.Clean(name))
		if normalized[key] != nil {
			return nil, invalid("项目快照包含重复路径")
		}
		normalized[key] = file
	}
	if len(normalized) == 0 {
		return nil, invalid("项目快照缺少文件")
	}
	readJSON := func(file *zip.File) (json.RawMessage, error) {
		if file == nil {
			return nil, invalid("项目快照缺少 manifest.json 或 project.json")
		}
		if file.UncompressedSize64 > uint64(JSONLimit) {
			return nil, capacity()
		}
		var buffer bytes.Buffer
		err := zipguard.Copy(ctx, file, &buffer, JSONLimit)
		if err != nil {
			return nil, err
		}
		raw := buffer.Bytes()
		if !object(raw) {
			return nil, invalid("项目快照必须包含 JSON 对象")
		}
		return raw, nil
	}
	raw, err := readJSON(normalized["manifest.json"])
	if err != nil {
		return nil, err
	}
	var manifest Manifest
	if json.Unmarshal(raw, &manifest) != nil {
		return nil, invalid("manifest.json 不是受支持的项目快照清单")
	}
	if err := manifest.Validate(); err != nil {
		return nil, err
	}
	if manifest.Application != expected {
		return nil, fault.New(422, "snapshot_application_mismatch", "项目快照属于其他应用")
	}
	if len(normalized) != len(manifest.Assets)+2 {
		return nil, invalid("项目快照包含未声明文件或缺少声明文件")
	}
	project, err := readJSON(normalized["project.json"])
	if err != nil {
		return nil, err
	}
	if int64(len(project)) != manifest.ProjectBytes || sha(project) != manifest.ProjectSHA {
		return nil, invalid("项目结构完整性校验失败")
	}
	files := map[string]*zip.File{}
	descriptions := map[string]Asset{}
	for _, asset := range manifest.Assets {
		// Membership is looked up by the exact declared path after case folding;
		// traversal and absolute paths remain rejected even if a clean path exists.
		if strings.ContainsAny(asset.Path, "\\\x00") || path.IsAbs(asset.Path) || strings.Contains("/"+asset.Path+"/", "/../") {
			return nil, invalid("项目快照包含不安全路径")
		}
		file := normalized[textutil.Fold(asset.Path)]
		if file == nil || file.UncompressedSize64 != uint64(asset.Bytes) || textutil.Fold(asset.Path) == "project.json" || textutil.Fold(asset.Path) == "manifest.json" {
			return nil, invalid("项目快照素材大小或清单不一致")
		}
		files[asset.ID] = file
		descriptions[asset.ID] = asset
	}
	return &Archive{Manifest: manifest, Project: project, files: files, descriptions: descriptions}, nil
}

// Copy verifies actual length, CRC and SHA-256. Callers stage all required
// members before recording an import decision; Open alone is not a file proof.
func (a *Archive) Copy(ctx context.Context, id string, out io.Writer) error {
	file := a.files[id]
	if file == nil {
		return invalid("快照引用了未声明的素材")
	}
	expected, found := a.descriptions[id]
	if !found {
		return invalid("快照素材清单已变化")
	}
	sum := sha256.New()
	err := zipguard.Copy(ctx, file, io.MultiWriter(out, sum), expected.Bytes)
	if err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != expected.SHA {
		return invalid("项目快照素材完整性校验失败")
	}
	return nil
}
