package protocol

type TranscriptSegment struct {
	Speaker string `json:"speaker"`
	Start   int64  `json:"start_ms"`
	End     int64  `json:"end_ms"`
	Text    string `json:"text"`
}

// TranscriptionSource is an explicit, account-owned import projection, never a private task snapshot.
type TranscriptionSource struct {
	TaskID   string              `json:"task_id"`
	Resource Resource            `json:"resource"`
	Text     string              `json:"text"`
	Segments []TranscriptSegment `json:"segments"`
}
