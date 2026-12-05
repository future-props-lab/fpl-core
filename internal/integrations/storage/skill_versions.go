package storage

import (
	"context"
	"regexp"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

var skillVersionPattern = regexp.MustCompile(`^v[1-9][0-9]*$`)

const versionProjection = `SELECT v.id,v.version,v.name,v.description,v.content_sha256,v.file_count,v.expanded_bytes,CAST(v.created_at AS TEXT) AS created_at FROM integration_skill_versions v JOIN integration_skills s ON s.id=v.skill_id WHERE s.owner_user_id=? AND s.id=?`

func (s *Store) SkillVersions(ctx context.Context, id string) ([]map[string]any, error) {
	if _, err := s.Record(ctx, "skills", id); err != nil {
		return nil, err
	}
	rows, err := sqlite.JSONRows(ctx, s.db, versionProjection+" ORDER BY v.created_at DESC,v.id", nil, "local-owner", id)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if err = integrationDates(row); err != nil {
			return nil, err
		}
	}
	return rows, nil
}
func (s *Store) SkillVersion(ctx context.Context, id, version string) (map[string]any, error) {
	if !validSkillSegment(id) || len(version) > 24 || !skillVersionPattern.MatchString(version) {
		return nil, fault.New(422, "invalid_skill_path", "Skill 版本标识无效")
	}
	rows, err := sqlite.JSONRows(ctx, s.db, versionProjection+" AND v.version=?", nil, "local-owner", id, version)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, fault.New(404, "not_found", "Skill 版本不存在")
	}
	if err = integrationDates(rows[0]); err != nil {
		return nil, err
	}
	return rows[0], nil
}
func validSkillSegment(value string) bool {
	return value != "" && value != "." && value != ".." && len(value) <= 200 && !strings.ContainsAny(value, "/\\\x00")
}
func (s *Store) skillVersionDirectory(ctx context.Context, id, version string) (*privatefile.Directory, string, error) {
	if _, err := s.SkillVersion(ctx, id, version); err != nil {
		return nil, "", err
	}
	// Absolute historical storage_path is not an authority: original offline
	// backups resolve from this account's checked layout and owned version.
	relative := "accounts/local-owner/integrations/skills/" + id + "/" + version
	directory, err := privatefile.OpenDirectory(s.root, relative, false)
	if err != nil {
		return nil, "", fault.New(404, "not_found", "Skill 版本内容不存在")
	}
	return directory, relative, nil
}
