package release

import (
	"os"
	"path/filepath"
	"runtime"
	"time"
)

type check struct {
	id      string
	cmd     []string
	tests   []string
	verify  func([]byte) error
	timeout time.Duration
}

// Deliberately re-run named acceptance cases. A zero exit from a broad go test
// command is also possible when a required case is skipped or removed.
func focusedCheck(id string, packages []string, tests ...string) check {
	cmd := []string{"env", "APERTURE_TEST_DISPLAY=headless", "APERTURE_TEST_DISPATCH_CLASSIFICATION=1", "go", "test", "-json", "-p", "1", "-count=1"}
	return check{id: id, cmd: append(cmd, packages...), tests: tests}
}

func acceptanceChecks() []check {
	return []check{
		focusedCheck("windows_and_collection", []string{"./internal/domain", "./internal/browser", "./internal/workspace", "./internal/api", "./internal/agent"},
			"TestExpectedTargetWireContract", "TestRealExpectedTargetRejectsDelayedInput",
			"TestPageLoadingPolicyAndQuickSessions", "TestPageLoadingRejectsInvalidSettingsAndPreviewsWithoutNetwork",
			"TestRealPageLoadingBeforeRequests", "TestRealReviewedLocalOverrides", "TestCLIPageLoadingAndPrivateOverrides",
			"TestRealSiteRulesAndPageFiles", "TestSiteSpecificFileRulesAndPreview", "TestPageFileEvidenceDistinguishesZeroFromUnknown",
			"TestVersionProbeFailureOnlyExposesKnownReasons",
			"TestPageFilesDrainsBeforeExternalControl", "TestPageFilesRedactionKeepsByteTotals",
			"TestQueuedFileChunkLossAndOtherTabEviction", "TestFileActionsRequireConfirmation",
			"TestPageFilesWhenDecisionAndDiagnosticsQueuesFill", "TestLostFileDecisionsStayBoundedAcrossMissingCompletions",
			"TestQueuedRunRejectsLoadingPolicyChange", "TestOverrideCatalogBoundaryAndExpiry",
			"TestLocalTestResponseEligibility", "TestCDPRespectsManagedPageLoading",
			"TestRealOverrideRequestCannotCrossTakeover", "TestOverrideRevocationBeforeDispatch",
			"TestQuickLoadingRequiresExactSettings", "TestOverrideReadDiscardsRevokedReply",
			"TestRunComparisonRequiresSameLoadingPolicy", "TestSaturatedLoadingStillResolvesPauses",
			"TestUnverifiedResponseRevokesPreviousApproval", "TestUnrelatedScriptCannotRevokeOnOverload",
			"TestObservationV2MovingAncestorRefusesClick", "TestFrameClickRejectsActiveMotionBetweenSteps",
			"TestObservationV2NestedOOPInputAndTargetedDigest",
			"TestCoordinatorResumeAllowsSlowRendererButHonorsCancellation", "TestCoordinatorSetupBudgetCoversFreshRenderers",
			"TestFreshTabSetupHonorsParentCancellation", "TestCoordinatorClosesUnconfiguredFreshTab",
			"TestStartupRejectsLostInitialPage", "TestMCPToolsHaveCommandReferenceRows",
			"TestAgentReplyKeepsExactIDsAndOmitsPrivateGrant",
			"TestGuardedHumanTakeoverPreservesAgentScope", "TestLiveTabsKeepOpeningOrderAcrossReadsAndRemoval",
			"TestHumanExpectedTargetChecksGenerationAfterQueue", "TestHumanExpectedTargetRejectsStaleCommandsAndBindsReplay",
			"TestRealLiveRowPages", "TestRowReadBoundsAndVisibility", "TestLiveRowsRecheckOriginAndDocument",
			"TestLiveRowsAndObservationsRespectComponentBoundaries",
			"TestRowReadRequiresCurrentLeaseAndValidSettings", "TestRowReadDiscardsReplyAfterTakeover",
			"TestLiveRowsRejectClosedTargetDuringFinalScopeCheck", "TestRowReadDiscardsReplyRevokedDuringStateRefresh",
			"TestObservationRefsSurviveHandleCleanupAndListRefresh", "TestObservationReferenceEvictionPreservesRecentlyUsedHandles",
			"TestRealExtractUsefulBoundedRecords", "TestCollectionLimitCountsUsefulRecords",
			"TestAppendedCollectionKeepsClippingEvidence", "TestSuccessfulResponseLargerThanFormerLimit",
			"TestReviewedFillStopsWhenFocusOrSensitivityChanges", "TestCompactStateKeepsCollectionReadLimits",
			"TestStateKeepsOperationAndAttentionInSameSnapshot", "TestStateRejectsPartialSnapshotOnEngineFailure",
			"TestStateInspectsIndependentWindowsWithoutBlockingEachOther", "TestNativePerformanceOptionsMatchEngineAndDisplay",
			"TestWave12RealConsoleAndNetworkRedactionAndLoss",
			"TestOversizedConsoleEventsDoNotQueueAheadOfBrowserReplies", "TestWave12RealConsoleFloodDoesNotBlockCoordinator",
			"TestTabSummaryReusesTargetListUntilPageChanges", "TestCoordinatorBootstrapSetupBoundsRetainedPage",
			"TestCommittedPageReservesTimeForReadinessProbe",
			"TestEngineVersionReadsDuringNativeLaunch", "TestCoordinatorNewBackgroundWindowGetsContentGeometry",
			"TestVoiceLocalTranscription", "TestVoiceRejectsInvalidInputsAndPrivateErrors",
			"TestVoiceDeadlineCancellationBusyAndOutputBounds", "TestVoiceUnavailableAndHTTPBoundary",
			"TestLargeSpeechWorkersRespectAvailableCapacity", "TestVoiceLanguagesAndTranslation", "TestVoiceAdditionalLanguageModel",
			"TestVoicePlannerOnlyReturnsReviewedSuggestions", "TestVoicePlannerRejectsBrokenResponses",
			"TestVoicePlannerHasNoImplicitNetworkFallback", "TestVoicePlannerCancellationAndConcurrency",
			"TestVoicePlannerFreefallIsExplicitAndIsolated",
			"TestShippedAgentTaskCollectsMultipleRowsAcrossPages", "TestAgentWindowTargetAndCollectionOptions", "TestShippedSkillRecipesMatchCommandContract", "TestShippedSkillMarkdownLinksResolve"),
		focusedCheck("private_data", []string{"./internal/api", "./internal/workspace", "./internal/proxyrelay"},
			"TestTokenScopesRotationAndDiagnostics", "TestRejectsUnsafePrivateTokenFiles",
			"TestAPIRejectsExposedDirectoryWithoutRepairingItSilently", "TestRepeatedAuthenticationRemainsDeniedUntilTokenPersistenceRecovers",
			"TestSavedProxySecretsStayPrivateAcrossHTTPInterfaces", "TestProxyPasteDuplicatesAndPrivacy",
			"TestProxyCheckDoesNotPublishReflectedAuthenticationSecrets", "TestSessionLaunchDoesNotPublishReflectedProxyAuthentication",
			"TestUnsupportedChallengeDoesNotEnterLogs", "TestCDPOriginPeerAndCredentialFences",
			"TestCDPResultRetainsOnlyTheAdmittedSessionEnvelope"),
		focusedCheck("profile_isolation", []string{"./internal/browser", "./internal/workspace"},
			"TestWorkerStopConfirmsAsynchronousRemoval",
			"TestDuplicateProfileSeparatesOriginStorage", "TestConcurrentProfilesSeparateOriginStorageAcrossRestartAndRestore",
			"TestQuickSessionsSeparateOriginStorageAndDiscardOnStop", "TestArchiveImportWithPortableCookiesInNativeChrome",
			"TestArchiveRecoveryBeforeRuntimeLaunch", "TestArchiveImportCleanupSurvivesLaunchAndShutdownFailure",
			"TestPortableArchivePolicyRejectsUnsafeCompatibilityBeforeLaunch", "TestPortableExportRejectsUnverifiedChromeStateBeforeWriting"),
		{id: "portable_chrome", cmd: []string{"env", "APERTURE_TEST_PORTABLE_REGULAR_CHROME=1", "go", "test", "-json", "./internal/workspace", "-count=1"}, tests: []string{"TestRealRegularChromePortableArchiveReopensSavedState"}},
		focusedCheck("configuration_integrity", []string{"./internal/api", "./internal/workspace", "./internal/browser", "./internal/agent", "./internal/store"},
			"TestProxyIndexMigrationPreservesV5Workspace", "TestProxyInventoryPagesAndStateAgree",
			"TestStrictJSONRoutesPreserveErrorBodies", "TestProfileConfigurationRejectsAmbiguousFields",
			"TestAmbiguousConfigurationCannotCreateOrReplaceState", "TestTaskConfigurationRejectsAmbiguousRowsAndBindings",
			"TestProfileConfigurationRoundTripAndOmittedFields", "TestWorkspaceConfigurationRejectsAmbiguousSettings",
			"TestWorkspaceConfigurationRejectsAmbiguousProxyAndTemplate", "TestWorkspaceConfigurationCanonicalRoundTrip",
			"TestBulkConfigurationRejectsAmbiguityBeforeScheduling", "TestBulkConfigurationExplicitClearOnlyAffectsSelectedProfile",
			"TestStrictProxyLaunchAcceptanceAndProvenance", "TestDisplayConflictRejectedBeforeLaunch",
			"TestExpectedProxyIPChecksEachBrowsingLaunch", "TestExpectedProxyIPConfigurationAndRestore",
			"TestExpectedProxyIPStopsChangedQueuedRun", "TestProxyCheckRejectsConfigurationChangeInFlight",
			"TestProxyGuardRejectsConcurrentProfileAndConnectionEdits",
			"TestStaticProxyThroughAgentAndChrome", "TestCLICommandReadsPrivateStdin",
			"TestExpectedProxyIPRefusesFailedConnectionAndNotifies", "TestExpectedProxyIPBulkChangesPreserveRequirement",
			"TestNativeCanvasReleaseRecipeKeepsSavedBuildsPinned", "TestNativeCanvasReviewedRecipePinsMatchFiles",
			"TestEnginePolicyRejectsDowngradeAndMissingPinnedBinary", "TestNativeAuthenticatedProxyNoDirectFallback"),
	}
}

func broadGoCheck(race bool) check {
	id := "go_tests"
	args := []string{"env", "APERTURE_TEST_DISPLAY=headless", "APERTURE_TEST_DISPATCH_CLASSIFICATION=1", "go", "test", "-p", "1", "-count=1", "-json", "-timeout=60m"}
	if race {
		id = "race"
		args = append(args, "-race")
	}
	// Packages share the host browser and display. Keep them serial and allow
	// for multiple complete package runs instead of Go's 10-minute default.
	args = append(args, "./cmd/...", "./desktop/...", "./internal/...", "./engine/...")
	return check{id: id, cmd: args, timeout: 100 * time.Minute}
}

func requiredChecks(binary, logDir string) []check {
	checks := []check{
		{id: "docs_explorer", cmd: []string{"npm", "run", "docs:test"}},
		{id: "docs", cmd: []string{"npm", "run", "docs:check"}},
		{id: "types", cmd: []string{"npm", "run", "typecheck"}},
		{id: "lint", cmd: []string{"npm", "run", "check"}},
		{id: "ui_unit", cmd: []string{"npm", "run", "-s", "test:ui"}, verify: requireUIUnitEvidence},
		{id: "engine_tools", cmd: []string{"npm", "run", "-s", "test:engine-tools"}, verify: func(output []byte) error {
			stderr, err := os.ReadFile(filepath.Join(logDir, "engine_tools.stderr.log"))
			if err != nil {
				return err
			}
			return requiredPythonTestsPassed(append(output, stderr...))
		}},
		broadGoCheck(false),
		broadGoCheck(true),
		{id: "vet", cmd: []string{"go", "vet", "./cmd/...", "./desktop/...", "./internal/...", "./engine/..."}},
		{id: "native_browser", cmd: []string{"go", "test", "-json", "./internal/browser", "-count=1"}, tests: []string{"TestRealNativeBrowserWorkspaceFlow"}},
		{id: "native_pages_upload", cmd: []string{"go", "test", "-json", "./internal/browser", "-count=1"}, tests: []string{"TestRealPagesAndUpload/chromium"}},
		{id: "browser_security", cmd: []string{"go", "test", "-json", "./internal/browser", "-count=1"}, tests: []string{"TestNativeLaunchKeepsBrowserSecurityDefaults", "TestRestartCleansNativeLaunchBeforeOwnerPublication", "TestFailedSetupClosesOwnedBrowserDuringInspectionOutage", "TestLegacyProfileRequiresExplicitEnginePolicy", "TestCaptureRenderedFieldsAndExactBinding", "TestNativeCrossSiteFramesRemainIsolated", "TestExplicitLegacyKeychainRecoveryPreservesCookie"}},
		{id: "headed_browser", cmd: []string{"env", "APERTURE_TEST_HEADED=1", "APERTURE_TEST_DISPLAY=", "APERTURE_TEST_DISPLAY_VISIBLE=1", "go", "test", "-json", "./internal/browser", "-count=1"}, tests: []string{"TestHeadedScopedNativeLaunch", "TestHeadedWorkspaceLoadMorePreservesDetailBudgetAndProvenance", "TestHeadedWorkspaceSequentialRunsWithStatePolling", "TestNaturalSequentialPracticeFieldsHeaded", "TestBackgroundWindowClickAfterNavigation", "TestBackgroundPageSelectionDoesNotActivateNativeWindow"}},
		{id: "recording", cmd: []string{"env", "APERTURE_TEST_RECORDING=1", "go", "test", "-json", "./internal/browser", "-count=1"}, tests: []string{"TestRealNativeBrowserWorkspaceFlow"}},
		{id: "npm_advisories", cmd: []string{"npm", "audit", "--audit-level=low", "--json"}, verify: checkNPMAdvisories},
		{id: "go_advisories", cmd: []string{"go", "run", "golang.org/x/vuln/cmd/govulncheck@v1.8.0", "-json", "./cmd/...", "./desktop/...", "./internal/..."}, verify: CheckGoAdvisories},
		{id: "binary_advisories", cmd: []string{"go", "run", "golang.org/x/vuln/cmd/govulncheck@v1.8.0", "-mode=binary", "-json", binary}, verify: CheckGoAdvisories},
	}
	checks = append(checks, acceptanceChecks()...)
	if runtime.GOOS == "darwin" {
		checks = append(checks, focusedCheck("native_canvas_restart", []string{"./internal/browser"},
			"TestVerifiedCanvasReopenChecksPriorVersionWithoutStartingAProbe", "TestBrowserProbeErrorsRemainPrivateAndSpecific"))
	}
	return append(checks, playwrightChecks(binary, logDir)...)
}
