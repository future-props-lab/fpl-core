"""Independent embedded services, real local media and synthetic ASR recovery."""

import os

import pytest

from acceptance_paths import ROOT
from four_app_browser import BrowserCase, PROJECT_FILES
from go_evidence import attach_go_receipt, run_go_checks
from go_page_fixture import Fixture, browser_engines

ORG = "github.com/future-props-lab/"
VIDEO = ORG + "video-editor/internal/"
AUDIO = ORG + "audio-annotation/internal/"
GALGAME = ORG + "galgame-workshop/internal/"

# These packages run in full, including future tests. Require explicit proofs of
# isolation, unknown-task recovery, FFmpeg rendering and publication.
FULL = {
    ORG + "fpl-core/packages/go/embedded": [
        "TestEmbeddedUnknownModelTaskSurvivesRestartWithoutResubmission",
        "TestEmbeddedLocalIdentityAndIndependentStoresWithoutCoreListener",
        "TestAllWorkshopIdentitiesUseTheirOwnEmbeddedCore",
        "TestStudioHTTPUsesEmbeddedSDKForTasksAndChunkedMedia",
        "TestActivatedPublicHistoryBoundaryRefusesChangedProofAndLeavesBusinessAccessible",
        "TestPublicHistoryProofIsOptionalButMalformedProofNeverActivates",
    ],
    VIDEO + "exporting": [
        "TestLocalExportProducesVerifiedH264AACAndRemovesStaging",
        "TestLocalExportUsesOriginalAudioMixAndPreservesItsSource",
        "TestExportCancellationReclaimsNativeSessionAndDoesNotPublishPartialMovie",
        "TestExportRejectsChangedOrForeignOriginalBeforeNativeExecution",
        "TestExportJournalRejectsIdentityChangesLinksAndUnknownCleanup",
        "TestExportPreflightAndFrozenRequestMatchOriginalOwnerContract",
        "TestExportPublicInputUsesOriginalDefaultsAndRequiredFields",
        "TestVideoPublisherChecksBytesOnReplayAndPreservesOriginalReceiptLabel",
        "TestVideoPublisherClassifiesKnownPreSQLRejectionWithoutHidingUnknownPrior",
        "TestVideoPublisherKeepsUnknownButDiscardsOnlyProvenRollback",
        "TestPartialTransferFailureRetainsOnlyObservedOriginal",
        "TestCleanupUncertaintyTakesPrecedenceOverCancellation",
        "TestInterruptedExportRetainsObservedPartialBytesBeforeStagingCleanup",
    ],
    VIDEO + "exporting/ledger": ["TestAttemptLedgerRequiresExplicitUpgradeAndKeepsOriginalPrefix"],
    VIDEO + "segmenthandoff": [
        "TestExplicitConnectionBindsOwnerOriginAndPreservesOriginalTransportWithoutRedirectOrRetry",
    ],
}

SELECTED = {
    ORG + "visual-workshop/internal/httpapi": [
        "TestSegmentHTTPRequiresExplicitIndependentGrantAndStatusCannotReplayOrLeakAfterRevocation",
    ],
    AUDIO + "httpapi": [
        "TestTranscriptionUploadReconcilesLostSubmitAfterRestart",
        "TestTranscriptionMissingUploadReceiptDoesNotReplay",
        "TestTranscriptionSavedRespectsRevisionAndRechecksAuthority",
        "TestTranscriptionCancellationStopsOnlyWaiting",
        "TestTranscriptionFailedTaskStaysBoundAcrossRestart",
        "TestTranscriptionRevocationDuringDispatch",
        "TestTranscriptionUploadRejectsUnauthorizedOrUnavailableModel",
    ],
    AUDIO + "storage": [
        "TestConcurrentIdempotentEditingAndOwnerIsolation",
        "TestProjectProjectionRenameAndOwnerFilter",
        "TestCreateProjectConcurrentReplayAndOriginalPreservation",
    ],
    GALGAME + "storage": [
        "TestSnapshotExportsOwnedOriginalAndTranscriptWithoutHistoryOrCredentials",
        "TestSnapshotImportPublishesWholeCopyWithMetadataAndSafeModelWarning",
        "TestSnapshotSourceProjectionFailureRecoversKnownPublicationWithoutInputs",
        "TestSnapshotDecisionRejectsAlteredBindingsBeforeOriginalPublication",
        "TestInterruptedSnapshotReservationAbortsOnlyUncommittedBatch",
        "TestASRHistoryIsOwnerScopedAndBoundedWithoutRewritingLegacyRows",
    ],
    GALGAME + "transcription": [
        "TestASRRunnerReconcilesUncertainSubmitWithoutRepeatingUploadOrModel",
        "TestASRUnknownTaskIsOnlyQueriedAndLegacyAssertionsAreNeverExecuted",
        "TestASRReceivedOutcomeSurvivesBusinessFailureAndLaterManualEditWins",
        "TestExplicitASRReadmissionRefreshesSessionButNeverReissuesUnknownAttempt",
        "TestLostASRUploadAfterWorkerReturnDoesNotRecreatePermission",
    ],
}

EDITOR = BrowserCase(
    "independent-workflows", "content", "在独立剪辑工坊保存并刷新",
    "真实浏览器新建时间线、修改颜色，重载后校验精确停帧中心像素。", PROJECT_FILES,
)


@pytest.mark.twp("independent-workflows.all")
def test_independent_workflows(twp_evidence):
    if not os.environ.get("FPL_TEST_VIDEO_ENGINE_PYTHON") or not os.environ.get("FPL_TEST_MEDIA_TOOL_DIRECTORY"):
        pytest.fail("请显式提供剪辑和公共媒体测试引擎。", pytrace=False)
    engines = browser_engines(ROOT, "video-editor", os.environ)
    tests = run_go_checks(FULL, all_tests=True, engines=engines)
    twp_evidence.step("验证独立身份、视频导出与交接", "使用真实本地 FFmpeg，核验音视频、原件、取消和发布。")
    tests += run_go_checks(SELECTED, engines=engines)
    twp_evidence.step("验证跨端授权、录音与 Galgame 恢复", "合成语音服务，核验回执丢失、重启防重发与原件快照。")
    attach_go_receipt(twp_evidence, "independent-workflows", tests)
    fixture = Fixture(applications=["video-editor"])
    try:
        EDITOR.run((fixture, fixture.prepare()), "video-editor", twp_evidence)
    finally:
        fixture.close()
