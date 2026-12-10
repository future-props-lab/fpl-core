import { createRoot } from "react-dom/client";
import {
  SharedFileBrowser,
  FileBrowserPicker,
} from "../../src/features/resources/FileBrowser";
import type {
  FileBrowserAdapter,
  FileBrowserItem,
  FileBrowserLocation,
} from "../../src/features/resources/fileBrowserTypes";
import theme from "../../src/shared/ui/theme.css?inline";
import { SpeechSynthesisResult } from "../../src/features/models/generation/SpeechSynthesisResult";
import { VideoEnhancementPanel } from "../../src/features/models/video-enhancement/VideoEnhancementPanel";
import { configureCorePlatform } from "../../src/platform/embedded";
import { CoreOwnerAccess } from "../../src/platform/auth/AccountAccess";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import speechStyles from "../../src/features/models/generation/speech-synthesis.css?inline";
import videoStyles from "../../src/features/models/video-enhancement/video-enhancement.css?inline";
import headerStyles from "../../src/features/models/workspace/model-test-header.css?inline";
import buttonStyles from "../../src/app/styles-foundation.css?inline";

const host = document.createElement("div");
document.body.append(host);
const root = createRoot(host);
const data: FileBrowserItem[] = [
  {
    key: "text",
    id: "text",
    type: "file",
    source: "application",
    name: "A说明.txt",
    mimeType: "text/plain",
    kind: "text",
    size: 10,
    updatedAt: "2026-11-28",
    canMove: true,
  },
  {
    key: "audio",
    id: "audio",
    type: "file",
    source: "application",
    name: "B录音.wav",
    mimeType: "audio/wav",
    kind: "audio",
    size: 30,
    updatedAt: "2026-11-29",
  },
];
const folders: FileBrowserItem[] = [
  {
    key: "target",
    id: "target",
    name: "目标素材目录",
    type: "folder",
    source: "application",
    mimeType: "",
    kind: "file",
    size: 0,
  },
];
const projects = Array.from({ length: 80 }, (_, i) => ({
  id: `project-${i}`,
  title:
    i === 73
      ? "先别急着当主角｜U17复核完整版｜一个足够长的测试项目名称"
      : "测试项目 " + i,
}));
let requests: FileBrowserLocation[] = [],
  changes: string[] = [],
  moves: unknown[] = [],
  closed = 0,
  failed = false;
const adapter: FileBrowserAdapter = {
  id: "selector-fixture",
  request: async () => new Response("fixture"),
  projects: async () => {
    if (failed) throw Error("模拟项目列表读取失败");
    return projects;
  },
  browse: async (location) => {
    requests.push(location);
    return { items: location.projectId ? [] : data, breadcrumbs: [] };
  },
  upload: async () => {},
  folders: async () => folders,
  move: async (item, folder) => {
    moves.push({ item: item.key, folder: folder?.key ?? null });
  },
};
Object.assign(window, {
  mountModelSelector(mode: "speech" | "speech-readonly" | "enhancement") {
    configureCorePlatform({
      apiPrefix: "/v1/core",
      routePrefix: "/core",
      csrfCookie: "fixture",
      product: { name: "测试工坊", projectsUrl: "/projects" },
    });
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    root.render(
      <QueryClientProvider client={client}>
        <CoreOwnerAccess
          profile={{
            id: "fixture",
            username: "fixture",
            display_name: "测试",
            role: "user",
            revision: 1,
            active: true,
            legacy: false,
          }}
          permissions={mode === "speech-readonly" ? [] : ["content.write"]}
        >
          <style>
            {theme + buttonStyles + speechStyles + videoStyles + headerStyles}
          </style>
          {mode === "enhancement" ? (
            <VideoEnhancementPanel
              models={[
                {
                  value: "fixture",
                  label: "测试增强模型",
                  providerKind: "local_ffmpeg",
                  capabilities: ["video_enhancement"],
                },
              ]}
              modelId="fixture"
              onSelectModel={() => {}}
              onSelectMode={() => {}}
            />
          ) : (
            <div className="model-speech-test">
              <SpeechSynthesisResult
                task={
                  {
                    id: "speech-fixture",
                    status: "completed",
                    result_available: true,
                    request_payload: { text: "用于界面验证的虚构语音结果" },
                  } as any
                }
              />
            </div>
          )}
        </CoreOwnerAccess>
      </QueryClientProvider>,
    );
  },
  mountFileBrowser(mode = "manager") {
    requests = [];
    changes = [];
    moves = [];
    closed = 0;
    failed = mode === "error";
    root.render(
      <>
        <style>{theme}</style>
        {mode === "picker" ? (
          <FileBrowserPicker
            adapter={adapter}
            projectId="project-0"
            close={() => {
              closed++;
              root.render(null);
            }}
          />
        ) : (
          <SharedFileBrowser
            adapter={adapter}
            onProjectChange={(id) => changes.push(id)}
          />
        )}
      </>,
    );
  },
  fixtureState: () => ({ requests, changes, moves, closed }),
  recoverProjects: () => {
    failed = false;
  },
});
