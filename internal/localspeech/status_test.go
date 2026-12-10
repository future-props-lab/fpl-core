package localspeech

import (
	"encoding/json"
	"os/exec"
	"testing"
)

func readyStatus() StatusFacts {
	return StatusFacts{Revision: 3, Enabled: true, Compatible: true, Weights: VerificationVerified, Environment: VerificationVerified}
}
func TestStatusKeepsInstallationActivationAndRuntimeIndependent(t *testing.T) {
	for _, weights := range []Verification{VerificationUnknown, VerificationMissing, VerificationVerified, VerificationInvalid, VerificationUnavailable} {
		for _, environment := range []Verification{VerificationUnknown, VerificationMissing, VerificationVerified, VerificationInvalid, VerificationUnavailable} {
			facts := readyStatus()
			facts.Weights = weights
			facts.Environment = environment
			facts.Runtime = RuntimeStatusFacts{LoadedModelID: QwenLarge, Busy: true}
			out, e := ProjectModelStatus(QwenSmall, facts)
			if e != nil {
				t.Fatal(e)
			}
			verified := weights == VerificationVerified && environment == VerificationVerified
			if out.Installed != verified || out.ReadyToExecute != verified || !out.Enabled || out.Loaded || !out.Busy {
				t.Fatal("facts conflated", weights, environment)
			}
			if !verified && out.ReasonCode == "" {
				t.Fatal("unknown/missing evidence hidden")
			}
		}
	}
	for _, change := range []string{"disabled", "incompatible", "cleanup", "management"} {
		facts := readyStatus()
		switch change {
		case "disabled":
			facts.Enabled = false
		case "incompatible":
			facts.Compatible = false
		case "cleanup":
			facts.Runtime.CleanupUnconfirmed = true
		case "management":
			facts.Management = &ManagementFact{ModelID: QwenSmall, State: "processing", Progress: 20}
		}
		out, e := ProjectModelStatus(QwenSmall, facts)
		if e != nil || !out.Installed || out.ReadyToExecute || out.ReasonCode == "" {
			t.Fatal("state fabricated readiness", change, e)
		}
	}
	facts := readyStatus()
	facts.Management = &ManagementFact{ModelID: Zonos, State: "failed"}
	if _, e := ProjectModelStatus(QwenSmall, facts); e == nil {
		t.Fatal("cross-model management accepted")
	}
	facts.Management = &ManagementFact{ModelID: QwenSmall, State: "failed", ProblemCode: "private/key/path"}
	out, e := ProjectModelStatus(QwenSmall, facts)
	if e != nil || out.Status != "installed" || out.ManagementProblemCode != "management_failed" {
		t.Fatal("failed latest task hid verified installation or leaked error")
	}
}

func TestStatusDisplayMatchesActualSourceLocalRows(t *testing.T) {
	// Run only the extracted async projection body with in-memory runtime/task
	// facts. No old service import, database, local directory or inference occurs.
	script := `import ast,asyncio,json,types
tree=ast.parse(open('../../maintenance/reference-python/dsh_core_worker/web_routes.py').read())
node=next(n for n in ast.walk(tree) if isinstance(n,ast.AsyncFunctionDef) and n.name=='local_rows')
result=[]
for installed in [False,True]:
 for enabled in [False,True]:
  for state in [None,'queued','running','processing','completed','failed','cancelled','interrupted','recoverable']:
   row={'id':'qwen3-tts-0.6b-base','installed':installed,'enabled':enabled,'loaded':False,'busy':True}
   async def status():return {'revision':3,'items':[row]}
   tasks=[] if state is None else [{'request':{'kind':'local','model':row['id']},'connection':{'kind':'local_management'},'status':state,'progress':27,'error':None}]
   runtime=types.SimpleNamespace(local=types.SimpleNamespace(status=status),store=types.SimpleNamespace(tasks=lambda:tasks))
   ns={'app':types.SimpleNamespace(state=types.SimpleNamespace(runtime=runtime))}
   exec(compile(ast.Module(body=[node],type_ignores=[]),'source-status','exec'),ns)
   out=asyncio.run(ns['local_rows']())['items'][0]
   result.append({'installed':installed,'enabled':enabled,'state':state,'status':out['status'],'progress':out['progress'],'loaded':out['loaded'],'busy':out['busy']})
print(json.dumps(result))
`
	raw, e := exec.Command("python3", "-I", "-c", script).Output()
	if e != nil {
		t.Fatal(e)
	}
	var rows []struct {
		Installed, Enabled, Loaded, Busy bool
		State                            *string
		Status                           string
		Progress                         int
	}
	if json.Unmarshal(raw, &rows) != nil || len(rows) != 36 {
		t.Fatal("bad Source rows")
	}
	for _, v := range rows {
		facts := readyStatus()
		facts.Enabled = v.Enabled
		facts.Runtime = RuntimeStatusFacts{LoadedModelID: QwenLarge, Busy: true}
		if !v.Installed {
			facts.Environment = VerificationUnknown
		}
		if v.State != nil {
			facts.Management = &ManagementFact{ModelID: QwenSmall, State: *v.State, Progress: 27}
		}
		got, e := ProjectModelStatus(QwenSmall, facts)
		if e != nil || got.Status != v.Status || got.Progress != v.Progress || got.Installed != v.Installed || got.Enabled != v.Enabled || got.Loaded != v.Loaded || got.Busy != v.Busy {
			t.Fatal("Source display differs", v, got.Status, e)
		}
	}
}
