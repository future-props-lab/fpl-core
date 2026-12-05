package localspeech

import "encoding/json"

// ModelDefinition is pinned metadata, never proof that anything is installed.
type ModelDefinition struct {
	ID, Label, Kind, Capability, Repository, License, ModelRevision string
	EnvironmentFamily, EnvironmentVersion, RequirementsSHA256       string
	DownloadBytes, RequiredDiskBytes                                int64
	Weights                                                         []Artifact
}

// SpeechDefinitions returns independent copies in Source manifest order. Only
// the three declared speech definitions are supported by this leaf component.
func SpeechDefinitions() ([]ModelDefinition, error) {
	var source struct {
		Models []struct {
			ID                   string     `json:"id"`
			Label                string     `json:"label"`
			Capability           string     `json:"capability"`
			Repository           string     `json:"repository"`
			License              string     `json:"license"`
			Revision             string     `json:"revision"`
			EnvironmentVersion   string     `json:"environment_version"`
			EnvironmentDiskBytes int64      `json:"environment_disk_bytes"`
			Files                []Artifact `json:"files"`
		} `json:"models"`
	}
	var provenance sourceManifest
	if json.Unmarshal(pinnedManifest, &source) != nil || json.Unmarshal(pinnedSource, &provenance) != nil {
		return nil, problem("speech_manifest_invalid")
	}
	locks := map[string]string{}
	for _, file := range provenance.Files {
		locks[file.Output] = file.SHA256
	}
	result := make([]ModelDefinition, 0, 3)
	for _, model := range source.Models {
		family, kind, environment := "qwen", "local_qwen_tts", "v1"
		switch model.ID {
		case QwenSmall, QwenLarge:
		case Zonos:
			family, kind, environment = "zonos", "local_zonos_tts", model.EnvironmentVersion
		default:
			continue
		}
		// Source runtime.resolve defaults the three speech definitions' absent
		// capability to speech_synthesis. Do not infer kinds from arbitrary names.
		if model.Capability == "" {
			model.Capability = "speech_synthesis"
		}
		if model.Capability != "speech_synthesis" || model.Revision == "" || environment == "" || !validSHA(locks[family+"/requirements.txt"]) {
			return nil, problem("speech_manifest_invalid")
		}
		var bytes int64
		for _, file := range model.Files {
			if file.Size < 0 || !validSHA(file.SHA256) || file.Path == "" {
				return nil, problem("speech_manifest_invalid")
			}
			bytes += file.Size
		}
		environmentBytes := model.EnvironmentDiskBytes
		if environmentBytes == 0 {
			environmentBytes = 2 << 30
		}
		result = append(result, ModelDefinition{ID: model.ID, Label: model.Label, Kind: kind, Capability: model.Capability, Repository: model.Repository, License: model.License, ModelRevision: model.Revision, EnvironmentFamily: family, EnvironmentVersion: environment, RequirementsSHA256: locks[family+"/requirements.txt"], DownloadBytes: bytes, RequiredDiskBytes: bytes*2 + environmentBytes, Weights: append([]Artifact(nil), model.Files...)})
	}
	if len(result) != 3 {
		return nil, problem("speech_manifest_invalid")
	}
	return result, nil
}

func speechDefinition(id string) (ModelDefinition, error) {
	all, e := SpeechDefinitions()
	if e != nil {
		return ModelDefinition{}, e
	}
	for _, d := range all {
		if d.ID == id {
			return d, nil
		}
	}
	return ModelDefinition{}, problem("unsupported_local_speech_model")
}

// InstallContract describes Source maintenance prerequisites and effects. It is
// pure metadata, not execution permission, an installer, an activation receipt
// or a second task manager. Root owns request replay, revision CAS and authority.
type InstallContract struct {
	Definition                            ModelDefinition
	Action                                string
	ReadOnly, RouteExistingManagementTask bool
	RequireRuntimeIdle                    bool
	// CloseRuntime is none, all (install/repair), or selected (stop/uninstall).
	CloseRuntime                                                               string
	RequireVerifiedWeightsBeforeEnvironmentChange                              bool
	RequireVerifiedWeightsBeforeEnable, RequireVerifiedEnvironmentBeforeEnable bool
	MayFetchPinnedRuntimeArtifacts, MayFetchPinnedWeights                      bool
	MayBuildEnvironment, AlwaysRebuildEnvironment, MayPublishWeights           bool
	RequireDependencySelfTest, RequireModelLoadSelfTest                        bool
	PreservePreviousEnvironmentUntilAccepted                                   bool
	MayRemoveModelWeights                                                      bool
	// Shared environments/download cache are never an uninstall target.
	PreserveEnvironment, PreserveDownloadCache                         bool
	EnvironmentRelative, ModelRelative, StagingRelative, CacheRelative string
	RequirementsRelative, RequirementsSHA256                           string
	RequireDependencyHashes, OnlyBinaryDependencies                    bool
	OfficialSourcePackages                                             []string
	SourceBuildNoDependencies, SourceBuildNoIsolation                  bool
	DependencyTimeoutSeconds, ModelSelfTestTimeoutSeconds              int
	PythonArchive, UVArchive, OfficialSource                           Artifact
	// EnableAfter is applied by the owner only after all required proofs and the
	// original config revision/authority have been rechecked. nil means unchanged.
	EnableAfter *bool
}

func MaintenanceContract(modelID, action string) (InstallContract, error) {
	d, e := speechDefinition(modelID)
	if e != nil {
		return InstallContract{}, e
	}
	if !member(action, "status", "install", "repair", "enable", "stop", "uninstall", "cancel") {
		return InstallContract{}, problem("unsupported_local_speech_action")
	}
	var m manifest
	if json.Unmarshal(pinnedManifest, &m) != nil {
		return InstallContract{}, problem("speech_manifest_invalid")
	}
	var source Artifact
	for _, v := range m.Models {
		if v.ID == modelID {
			source = v.Source
		}
	}
	c := InstallContract{Definition: d, Action: action, CloseRuntime: "none", PreserveEnvironment: true, PreserveDownloadCache: true, EnvironmentRelative: "environments/v1", ModelRelative: "models/" + modelID, StagingRelative: "staging/" + modelID, CacheRelative: "downloads", RequirementsRelative: d.EnvironmentFamily + "/requirements.txt", RequirementsSHA256: d.RequirementsSHA256, PythonArchive: m.Python, UVArchive: m.UV, OfficialSource: source, RequireDependencyHashes: true, OnlyBinaryDependencies: true, DependencyTimeoutSeconds: 900, ModelSelfTestTimeoutSeconds: 300}
	if d.EnvironmentFamily == "zonos" {
		c.EnvironmentRelative = "environments/zonos3/" + d.EnvironmentVersion
		c.OnlyBinaryDependencies = false
		c.OfficialSourcePackages = []string{"model", "servers/mlx"}
		c.SourceBuildNoDependencies = true
		c.SourceBuildNoIsolation = true
		c.DependencyTimeoutSeconds = 1800
	}
	setEnabled := func(value bool) { c.EnableAfter = &value }
	switch action {
	case "status":
		c.ReadOnly = true
	case "cancel":
		c.RouteExistingManagementTask = true
	case "install", "repair":
		c.RequireRuntimeIdle = true
		c.CloseRuntime = "all"
		c.MayFetchPinnedRuntimeArtifacts = true
		c.MayBuildEnvironment = true
		c.RequireDependencySelfTest = true
		c.RequireModelLoadSelfTest = true
		c.PreservePreviousEnvironmentUntilAccepted = true
		c.RequireVerifiedWeightsBeforeEnable = true
		c.RequireVerifiedEnvironmentBeforeEnable = true
		setEnabled(true)
		if action == "repair" {
			c.RequireVerifiedWeightsBeforeEnvironmentChange = true
			c.AlwaysRebuildEnvironment = true
		} else {
			c.MayFetchPinnedWeights = true
			c.MayPublishWeights = true
		}
	case "enable":
		c.RequireRuntimeIdle = true
		c.RequireVerifiedWeightsBeforeEnable = true
		c.RequireVerifiedEnvironmentBeforeEnable = true
		setEnabled(true)
	case "stop", "uninstall":
		c.RequireRuntimeIdle = true
		c.CloseRuntime = "selected"
		c.MayRemoveModelWeights = action == "uninstall"
		setEnabled(false)
	}
	return c, nil
}
