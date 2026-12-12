"""Current synthetic Go checks. These do not replay legacy desktop acceptance."""

import pytest

from go_evidence import attach_go_receipt, run_go_checks

CORE = "github.com/future-props-lab/fpl-core/"
VISUAL = "github.com/future-props-lab/visual-workshop/"
CASES = {
    "visual-migration": ("视觉合成数据迁移", "保留原件与历史引用，拒绝越权、篡改和覆盖已有数据，支持中断后续做。", {
        VISUAL + "cmd/fpl-migrate-visual": [
            "TestOfflineCLIRequiresPrivateExplicitEvidenceAndNeverReportsActivation",
        ],
        VISUAL + "internal/migration": [
            "TestSourceBusinessPreservesUpgradesAndRestarts",
            "TestSourceBusinessWholeDatabaseReferenceProof",
            "TestSourceBusinessReferenceOwnershipAndProofFailures",
            "TestSourceBusinessAssemblyPreservesEmptyBackupAndReconcilesInterruptedCheckpoint",
            "TestSourceBusinessAssemblyRefusesExistingNonemptyApplication",
            "TestVisualSidefilesArchiveIsProviderOwnedAndIndependentOfFrozenSource",
            "TestCompressedHistoricalReceiptRetainsOriginalReferences",
            "TestSourceBusinessHeldReadRejectsMidCopyChanges",
            "TestSourceBusinessReceiptTamperingAndSymlinkedTargets",
        ],
    }),
    "identity-restoration": ("合成身份与存储恢复", "显式映射旧归属，禁止覆盖已有身份库，配置恢复和任务重启不重发。", {
        CORE + "packages/go/apphost": [
            "TestCoreIdentityBoundaryAndExplicitLegacyOwnerMapping",
            "TestDesktopLocalEntryUsesOriginalIdentityAndRejectsInventedState",
        ],
        CORE + "internal/identity": [
            "TestIdentitySnapshotImportPreservesAllTablesOpaqueCellsAndExactTimes",
            "TestIdentityImportRollbackAndExistingDestinationProtection",
        ],
        CORE + "internal/tenants": ["TestSourceProfileAfterRealSyntheticIdentityImport"],
        CORE + "internal/taskstore": [
            "TestSourceCatalogImportConfigsPreservesRevisionAndPrivateIntentAcrossRestart",
            "TestWorkspaceImportKeepsIdentityOfEvidenceAndNeverOwnsExecution",
        ],
        CORE + "packages/go/embedded": [
            "TestEmbeddedUnknownModelTaskSurvivesRestartWithoutResubmission",
            "TestEmbeddedLocalIdentityAndIndependentStoresWithoutCoreListener",
        ],
    }),
    "approved-integrations": ("合成审批与回环 HTTP 执行", "审批绑定账号和请求，精确保留数值，实际回环调用一次，重启不重放。", {
        CORE + "internal/httpapi": [
            "TestAssistantIntegrationActualActionManagerCallsLocalHTTPOnce",
            "TestAssistantIntegrationRejectsMissingRevisionAndPayloadIdentity",
        ],
        CORE + "internal/assistant": [
            "TestOriginalApprovalFingerprints",
            "TestApprovalCASAccountAndRunBoundariesNeverExecute",
            "TestActionOutcomeRetainsExactResultAcrossSQLiteCloseAndStartup",
        ],
        CORE + "internal/taskstore": [
            "TestIntegrationEvidenceSurvivesRestartWithoutReacquiringExecution",
            "TestImportedMarkedTaskAndUnknownJournalCannotAcquireExecution",
        ],
    }),
}


@pytest.mark.parametrize("case", [
    pytest.param(key, id=key, marks=pytest.mark.twp("current-go-boundaries." + key)) for key in CASES
])
def test_current_go_boundaries(case, twp_evidence):
    title, expected, targets = CASES[case]
    tests = run_go_checks(targets)
    attach_go_receipt(twp_evidence, case, tests)
    twp_evidence.step(title, expected)
