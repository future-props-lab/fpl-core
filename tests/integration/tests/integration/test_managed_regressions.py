"""Seven current providers, isolated storage, loopback plugin transports and local Git."""

import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

import pytest

from acceptance_paths import ROOT
from go_evidence import run_go_checks
from node_evidence import require_connector, verified_tap

CORE = "fpl-core"
STORAGE = {
    CORE: [
        "TestConcurrentAdmissionIsIdempotent",
        "TestIntegrationClaimAndEventsRollbackWhenTaskWriteIsIgnored",
        "TestQueueOnlyCancellationRequiresSameTransactionNativeUnissuedProof",
    ],
    "visual-workshop": [
        "TestCreateReceiptAfterRevisionAndRemoval",
        "TestCreateRejectsMismatchedLegacyReceipt",
        "TestTextCanvasWritePersistsCASOwnerAndReferenceOutcome",
        "TestArchiveCardsAtomicCASOwnershipAndRetainedMedia",
    ],
    "video-editor": [
        "TestCreateReceiptAfterRevisionAndRemoval",
        "TestCreateCannotReplayLegacyReceiptAfterDeletion",
        "TestCreateRejectsMismatchedLegacyReceipt",
        "TestTimelinePersistsOperationReceiptAndReplayReturnsCurrentSnapshot",
        "TestTimelineRevocationAfterPreparationRollsBackRowsAndPins",
    ],
    "presentation-workshop": [
        "TestConcurrentCreationAndSceneEditingHaveOneAtomicResult",
        "TestProjectCreationRequiresAuthorization",
        "TestDeletedProjectCannotReplaySaveOrTemplate",
        "TestDerivedCreateReplaysAfterSourceChanges",
        "TestProjectEditRollbackAndRetry",
        "TestPublishedArchiveWithoutReceiptChecksProject",
        "TestBundlePublicationIsAtomicAndReplayRetainsBothSnapshots",
        "TestRejectedSourceTransactionRollsBackBusinessAndDoesNotCommitReferences",
    ],
    "thought-workshop": [
        "TestFileProjectReferencesActivityAndRevision",
        "TestFileProjectReferencesCurrentTableOnly",
        "TestFileProjectReferencesStoredDocuments",
        "TestKnowledgeCreationReplaysOnceAndPreservesHomeHistory",
        "TestDuplicateRollbackRetryAndPerDocumentSourceGuard",
        "TestTemplateCopyIsAtomicIndependentAndRetainsOriginals",
    ],
    "galgame-workshop": [
        "TestCreateProjectReceiptOwnerVersionAndExpiry",
        "TestCreateProjectReceiptRollsBackWithStory",
        "TestProjectIgnoredUpdateConflicts",
        "TestProjectDeletionRollsBackReceiptsAndOriginals",
        "TestStoryFormatBatchFailureRollsBackEveryDocumentAndPreparedPin",
        "TestASRHistoryIsOwnerScopedAndBoundedWithoutRewritingLegacyRows",
    ],
    "audio-annotation": [
        "TestConcurrentIdempotentEditingAndOwnerIsolation",
        "TestReceiptFailureRollsBackDocument",
        "TestCreateRequiresAllRowsAndCanRetryAnAbortedAttempt",
        "TestDeletedAndDamagedProjectReceipts",
        "TestIgnoredDocumentWritesNeverPublish",
        "TestAnnotationEditSessionAndHardDelete",
    ],
}
CORE_SUITES = {
    "tests/file-browser-projects.test.mjs": 6,
    "tests/dsh-runtime.test.mjs": 1,
    "tests/embedded-dsh-runtime.test.mjs": 4,
    "tests/app-distribution.test.mjs": 2,
}
CONSUMER = "examples/consumer.ts"
TSC = "node_modules/typescript/bin/tsc"
DEPENDENCY = "tests/test_core_dependency.py"


def package(provider):
    store = "taskstore" if provider == CORE else "storage"
    return f"github.com/future-props-lab/{provider}/internal/{store}"


def check_inputs():
    for provider in STORAGE:
        require_connector(ROOT / "repos" / provider)
        files = [*CORE_SUITES, TSC, CONSUMER] if provider == CORE else ["tests/plugin.test.mjs", DEPENDENCY]
        for name in files:
            path = ROOT / "repos" / provider / name
            if not path.is_file() or not path.stat().st_size:
                pytest.fail(f"缺少验收输入 {provider}/{name}", pytrace=False)


def execute(repo, args):
    with tempfile.TemporaryDirectory(prefix="fpl-protocol-") as home:
        env = dict(
            PATH=os.environ["PATH"], HOME=home, TMPDIR=home, TMP=home, TEMP=home,
            GIT_CONFIG_NOSYSTEM="1", GIT_TERMINAL_PROMPT="0", GIT_ALLOW_PROTOCOL="file",
            LANG="en_US.UTF-8", DSH_HOME=str(Path(home) / "dsh"),
        )
        result = subprocess.run(args, cwd=repo, env=env, capture_output=True, timeout=180)
    if result.returncode:
        pytest.fail(f"{repo.name} 的 {args[-1]} 验收失败，退出码 {result.returncode}。", pytrace=False)
    return result


def check_provider(provider, go_tests):
    repo = ROOT / "repos" / provider
    suites = CORE_SUITES if provider == CORE else {"tests/plugin.test.mjs": 3}
    counts = {}
    for name, minimum in suites.items():
        result = execute(repo, ["node", "--test", "--test-reporter=tap", name])
        counts[name] = verified_tap(result, minimum)
    row = {"plugin": provider, "go": [t for t in go_tests if t["package"] == package(provider)], "node": counts}
    if provider == CORE:
        execute(repo, ["node", TSC, "--noEmit", "--strict", "--target", "es2023",
                       "--module", "nodenext", "--moduleResolution", "nodenext", CONSUMER])
        row["strictTypes"] = CONSUMER
    else:
        result = execute(repo, [sys.executable, "-I", "-B", DEPENDENCY, "-q"])
        # unittest returns zero even with no matching tests or skipped cases.
        match = re.search(rb"^Ran (\d+) tests? in [^\n]+\s+OK\s*\Z", result.stderr, re.MULTILINE)
        if not match or int(match[1]) < 8:
            pytest.fail(f"{provider} 的本地 Git 依赖选择测试缺失或未全部通过。", pytrace=False)
        row["coreDependency"] = int(match[1])
    return row


@pytest.mark.twp("protocol-regression.all")
def test_provider_regressions(request):
    try:
        evidence = request.getfixturevalue("twp_evidence")
    except pytest.FixtureLookupError:
        evidence = None
    check_inputs()
    go_tests = run_go_checks({package(provider): names for provider, names in STORAGE.items()})
    rows = []
    for provider in STORAGE:
        row = check_provider(provider, go_tests)
        rows.append(row)
        if evidence:
            proof = "公开 API 示例严格类型检查" if provider == CORE else "临时 Git 仓库的固定版本和本地切换"
            evidence.step(f"{provider} 存储与协议回归", f"合成存储，隔离的本地插件测试，{proof}。")
    parent = ROOT / ".local/plugin-managed-setup"
    parent.mkdir(parents=True, exist_ok=True)
    output = Path(tempfile.mkdtemp(prefix="protocol-", dir=parent)) / "regression-summary.json"
    output.write_text(json.dumps(rows, indent=2) + "\n")
    if evidence:
        evidence.attach(output, mime="application/json")
