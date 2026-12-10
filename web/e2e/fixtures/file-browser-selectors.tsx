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
