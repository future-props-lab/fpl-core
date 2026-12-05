package localspeech

// Verification is a separately observed fact. Unknown is intentionally not a
// claim of absence; a copied ready file or enabled config never sets Verified.
type Verification string

const (
	VerificationUnknown     Verification = "unknown"
	VerificationMissing     Verification = "missing"
	VerificationVerified    Verification = "verified"
	VerificationInvalid     Verification = "invalid"
	VerificationUnavailable Verification = "unavailable"
)

func (v Verification) valid() bool {
	return member(string(v), "unknown", "missing", "verified", "invalid", "unavailable")
}

type RuntimeStatusFacts struct {
	LoadedModelID            string
	Busy, CleanupUnconfirmed bool
}
type ManagementFact struct {
	ModelID, State string
	Progress       int
	ProblemCode    string
}
type StatusFacts struct {
	Revision             int64
	Enabled, Compatible  bool
	Weights, Environment Verification
	Runtime              RuntimeStatusFacts
	// The owning controller chooses the latest task for this exact model. This
	// leaf neither scans all tasks nor substitutes an older successful record.
	Management *ManagementFact
}
type ModelStatus struct {
	Definition                                   ModelDefinition
	Revision                                     int64
	Status                                       string
	Enabled, Compatible, Installed, Loaded, Busy bool
	Weights, Environment                         Verification
	ReadyToExecute                               bool
	ReasonCode, ManagementProblemCode            string
	Progress                                     int
}

// ProjectModelStatus follows Source local_rows display priority, without any
// filesystem/network/process access. It cannot attest an environment or grant
// permission to run; ReadyToExecute is only a projection of supplied evidence.
func ProjectModelStatus(modelID string, f StatusFacts) (ModelStatus, error) {
	d, e := speechDefinition(modelID)
	if e != nil {
		return ModelStatus{}, e
	}
	if f.Weights == "" {
		f.Weights = VerificationUnknown
	}
	if f.Environment == "" {
		f.Environment = VerificationUnknown
	}
	if f.Revision < 0 || !f.Weights.valid() || !f.Environment.valid() {
		return ModelStatus{}, problem("invalid_local_speech_status")
	}
	o := ModelStatus{Definition: d, Revision: f.Revision, Status: "not_installed", Enabled: f.Enabled, Compatible: f.Compatible, Installed: f.Weights == VerificationVerified && f.Environment == VerificationVerified, Loaded: f.Runtime.LoadedModelID == modelID, Busy: f.Runtime.Busy, Weights: f.Weights, Environment: f.Environment}
	active, failed := false, false
	if task := f.Management; task != nil {
		if task.ModelID != modelID || !member(task.State, "queued", "running", "processing", "completed", "failed", "cancelled", "interrupted", "recoverable") || task.Progress < 0 || task.Progress > 100 {
			return ModelStatus{}, problem("invalid_local_speech_management_fact")
		}
		active = member(task.State, "queued", "running", "processing")
		failed = task.State == "failed"
		o.Progress = task.Progress
		if task.ProblemCode != "" {
			if member(task.ProblemCode, "unsupported_platform", "model_not_installed", "dependency_missing", "insufficient_disk", "download_failed", "checksum_mismatch", "environment_not_ready", "runtime_self_test_failed", "management_cancelled", "process_cleanup_unconfirmed") {
				o.ManagementProblemCode = task.ProblemCode
			} else {
				o.ManagementProblemCode = "management_unconfirmed"
				if failed {
					o.ManagementProblemCode = "management_failed"
				}
			}
		}
	}
	switch {
	case active:
		o.Status = "installing"
	case o.Installed:
		o.Status = "installed"
	case failed:
		o.Status = "failed"
	}
	switch {
	case f.Runtime.CleanupUnconfirmed:
		o.ReasonCode = "process_cleanup_unconfirmed"
	case !f.Compatible:
		o.ReasonCode = "unsupported_platform"
	case active:
		o.ReasonCode = "management_in_progress"
	case f.Weights != VerificationVerified:
		o.ReasonCode = "weights_" + string(f.Weights)
	case f.Environment != VerificationVerified:
		o.ReasonCode = "environment_" + string(f.Environment)
	case !f.Enabled:
		o.ReasonCode = "model_disabled"
	}
	o.ReadyToExecute = o.Installed && f.Enabled && f.Compatible && !f.Runtime.CleanupUnconfirmed && !active
	return o, nil
}
