package protocol

type LifecycleBlocker struct {
	Kind  string `json:"kind"`
	ID    string `json:"id,omitempty"`
	Error string `json:"error,omitempty"`
}
type LifecycleReceipt struct {
	Blocked   []LifecycleBlocker `json:"blocked"`
	Paused    bool               `json:"paused"`
	Operation string             `json:"operation"`
}
