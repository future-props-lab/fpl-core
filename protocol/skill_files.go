package protocol

type SkillRead struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Path    string `json:"path"`
	View    string `json:"view"`
}

type SkillFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Kind string `json:"kind"`
}
type SkillFiles struct {
	Version string      `json:"version"`
	Files   []SkillFile `json:"files"`
}
type SkillText struct {
	Version string `json:"version"`
	Path    string `json:"path"`
	Content string `json:"content"`
}
