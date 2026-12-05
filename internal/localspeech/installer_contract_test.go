package localspeech

import "testing"

func TestPinnedSpeechDefinitionsIndependentAndAccurate(t *testing.T) {
	defs, e := SpeechDefinitions()
	if e != nil {
		t.Fatal(e)
	}
	expected := []struct {
		id               string
		download, budget int64
	}{{QwenSmall, 2516140464, 7179764576}, {QwenLarge, 4544210194, 11235904036}, {Zonos, 6744413120, 21005019008}}
	for i, want := range expected {
		d := defs[i]
		if d.ID != want.id || d.DownloadBytes != want.download || d.RequiredDiskBytes != want.budget || d.Capability != "speech_synthesis" || d.ModelRevision == "" || !validSHA(d.RequirementsSHA256) {
			t.Fatal("pinned metadata changed", d.ID)
		}
	}
	defs[0].Weights[0].SHA256 = "mutated"
	again, e := SpeechDefinitions()
	if e != nil || again[0].Weights[0].SHA256 == "mutated" {
		t.Fatal("shared manifest mutated")
	}
}
func TestMaintenanceActionsAreOnlySourceScopedPlans(t *testing.T) {
	for _, id := range []string{QwenSmall, QwenLarge, Zonos} {
		for _, action := range []string{"status", "install", "repair", "enable", "stop", "uninstall", "cancel"} {
			t.Run(id+"/"+action, func(t *testing.T) {
				c, e := MaintenanceContract(id, action)
				if e != nil {
					t.Fatal(e)
				}
				if !validSHA(c.PythonArchive.SHA256) || !validSHA(c.UVArchive.SHA256) || !c.PreserveEnvironment || !c.PreserveDownloadCache || c.ModelRelative != "models/"+id {
					t.Fatal("unsafe artifact/removal contract")
				}
				mutatesEnv := action == "install" || action == "repair"
				if c.MayFetchPinnedRuntimeArtifacts != mutatesEnv || c.MayBuildEnvironment != mutatesEnv || c.RequireModelLoadSelfTest != mutatesEnv || c.MayFetchPinnedWeights != (action == "install") || c.MayPublishWeights != (action == "install") || c.MayRemoveModelWeights != (action == "uninstall") {
					t.Fatal("implicit install/download/remove possibility")
				}
				switch action {
				case "repair":
					if !c.RequireVerifiedWeightsBeforeEnvironmentChange || !c.AlwaysRebuildEnvironment || !c.PreservePreviousEnvironmentUntilAccepted || c.CloseRuntime != "all" {
						t.Fatal("repair may touch unverified old environment")
					}
				case "enable":
					if !c.RequireVerifiedEnvironmentBeforeEnable || !c.RequireVerifiedWeightsBeforeEnable || c.CloseRuntime != "none" {
						t.Fatal("enable fabricated installation")
					}
				case "stop", "uninstall":
					if c.EnableAfter == nil || *c.EnableAfter || c.CloseRuntime != "selected" {
						t.Fatal("stop/uninstall changed unrelated worker")
					}
				case "status":
					if !c.ReadOnly || c.EnableAfter != nil || c.RequireRuntimeIdle {
						t.Fatal("status has side effects")
					}
				case "cancel":
					if !c.RouteExistingManagementTask || c.EnableAfter != nil || c.RequireRuntimeIdle {
						t.Fatal("cancel created a second manager")
					}
				}
				if id == Zonos {
					if c.EnvironmentRelative != "environments/zonos3/a50e14117d99181ba7f28047b451ba03ba1a09a9" || c.OnlyBinaryDependencies || !c.SourceBuildNoDependencies || !c.SourceBuildNoIsolation || len(c.OfficialSourcePackages) != 2 || c.DependencyTimeoutSeconds != 1800 || !validSHA(c.OfficialSource.SHA256) {
						t.Fatal("Zonos independent source build lost")
					}
				} else {
					if c.EnvironmentRelative != "environments/v1" || !c.OnlyBinaryDependencies || len(c.OfficialSourcePackages) != 0 {
						t.Fatal("Qwen isolated lock lost")
					}
				}
			})
		}
	}
	if _, e := MaintenanceContract("local-custom-zonos", "install"); e == nil {
		t.Fatal("name guessed into supported model")
	}
	if _, e := MaintenanceContract(QwenSmall, "attach"); e == nil {
		t.Fatal("catalog mutation entered installer")
	}
	first, _ := MaintenanceContract(QwenSmall, "install")
	*first.EnableAfter = false
	second, _ := MaintenanceContract(QwenSmall, "install")
	if !*second.EnableAfter {
		t.Fatal("shared action fact mutated")
	}
}
