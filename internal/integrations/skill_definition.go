package integrations

import "encoding/json"

type SkillDefinition struct {
	Enabled        bool   `json:"enabled"`
	DefaultVersion string `json:"default_version"`
	// nil means omitted, distinct from an explicit empty list.
	Tags *[]string `json:"-"`
}

func prepareSkill(change Change, raw json.RawMessage) (Change, error) {
	var input struct {
		Expected       int64    `json:"expected_revision"`
		Enabled        bool     `json:"enabled"`
		DefaultVersion string   `json:"default_version"`
		Tags           []string `json:"tags"`
	}
	if err := normalizeBody("SkillUpdateIn", raw, &input); err != nil {
		return change, err
	}
	d := &SkillDefinition{Enabled: input.Enabled, DefaultVersion: input.DefaultVersion}
	var supplied map[string]json.RawMessage
	if err := json.Unmarshal(raw, &supplied); err != nil {
		return change, err
	}
	if _, ok := supplied["tags"]; ok {
		tags := cleanTags(input.Tags)
		d.Tags = &tags
	}
	change.Skill = d
	change.Expected = input.Expected
	return change, nil
}
