// Both the prepared suite and the workspace run from the combination root.
// Python entry points are owned by this suite, including the nested checkout.
type Options = { mocked?: boolean; filter?: string };

export function acceptanceConfig(prefix = "") {
  function pytest(name: string, seconds: number, options: Options = {}) {
    const file = prefix + "tests/integration/test_" + name + ".py";
    return {
      type: "pytest",
      command: process.env.FPL_TEST_PYTHON || ".runtime/acceptance/bin/python",
      args: [
        "-m", "pytest", file, "-q",
        ...(options.filter ? ["-k", options.filter] : []),
      ],
      testFiles: [file, prefix + "testwithproof.config.ts", prefix + "tests/integration/acceptance_paths.py"],
      dependencies: options.mocked ? "mocked" : "real",
      timeoutMs: seconds * 1000,
    };
  }

  const playwright = (config: string, seconds: number) => ({
    type: "playwright",
    command: "node",
    args: ["repos/video-editor/web/node_modules/@playwright/test/cli.js", "test", "--config", config],
    testFiles: [config],
    dependencies: "real",
    timeoutMs: seconds * 1000,
  });

  return {
    name: "FPL 工坊联动验收",
    root: ".",
    executors: {
      currentGoBoundaries: pytest("current_go_boundaries", 900),
      sixEditorShutdown: pytest("six_editor_shutdown", 1800),
      visualLibraryRelocation: playwright("repos/fpl-core/tests/integration/visual-library-relocation.playwright.config.mjs", 900),
      legacyLibraryRelocation: playwright("repos/fpl-core/tests/integration/legacy-library-relocation.playwright.config.mjs", 900),
      libraryRelocation: playwright("repos/fpl-core/tests/integration/library-relocation.playwright.config.mjs", 900),
      publicSourceHistory: playwright("tests/integration/public-source-history.playwright.config.mjs", 540),
      threeGoSourceEmbedded: playwright("tests/integration/three-go-source-embedded.playwright.config.mjs", 540),
      threeGoEmbedded: playwright("tests/integration/three-go-embedded.playwright.config.mjs", 420),
      nativeVideoExport: pytest("native_video_export", 900),
      fourSkillReads: pytest("four_app_skill_reads", 900),
      fourConfigurationGuard: pytest("four_app_configuration_guard", 900),
      fourIntegrationConfiguration: pytest("four_app_integration_configuration", 900),
      fourFileImports: pytest("four_app_file_imports", 900),
      fourAssistantRecords: pytest("four_app_assistant_records", 900),
      nativeManaged: pytest("native_managed_installation", 1200),
      localAuthorization: pytest("native_browser_authorization", 600),
      fourNativeDemand: pytest("four_app_native_demand", 600),
      fourEditorLifecycle: pytest("four_app_editor_lifecycle", 600),
      fourAssistantPages: pytest("four_app_assistant_pages", 600),
      fourEditorContent: pytest("four_app_editor_content", 600),
      fourCommonPages: pytest("four_app_common_pages", 600),
      fourNativeHarness: pytest("four_app_native_harness", 600),
      fourGoPages: pytest("four_app_go_pages", 600),
      fourHarness: pytest("four_app_harness", 240, { mocked: true }),
      unifiedHub: pytest("core_hub_lifecycle", 900, { filter: "not test_embedded_go_connectors" }),
      packedEmbeddedGo: pytest("core_hub_lifecycle", 900, { filter: "test_embedded_go_connectors" }),
      projectCreateRecovery: pytest("project_create_recovery", 1200, { mocked: true }),
      fileBrowser: pytest("file_browser_redesign", 1800),
      cacheUpgrade: pytest("desktop_recovery", 240, { filter: "http_cache_upgrade" }),
      recoveryUi: pytest("desktop_recovery", 1200, { filter: "updated_desktop_ui" }),
      desktopAudio: pytest("embedded_desktop", 180, { filter: "audio" }),
      desktopGalgame: pytest("embedded_desktop", 180, { filter: "galgame" }),
      desktopThought: pytest("embedded_desktop", 180, { filter: "thought" }),
      desktopPresentation: pytest("embedded_desktop", 180, { filter: "presentation" }),
      desktopVideo: pytest("embedded_desktop", 180, { filter: "video" }),
      desktop: pytest("embedded_desktop", 180, { filter: "visual" }),
      packages: pytest("managed_packages", 120),
      hosts: pytest("managed_hosts", 1800),
      regressions: pytest("managed_regressions", 600, { mocked: true }),
      workflows: pytest("managed_workflows", 900, { mocked: true }),
    },
  };
}

export default acceptanceConfig();
