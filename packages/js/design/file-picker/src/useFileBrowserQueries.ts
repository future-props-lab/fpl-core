import { useEffect, useState } from "react";
import type {
  FileBrowserAdapter,
  FileBrowserLocation,
  FileBrowserPage,
  FileBrowserProject,
} from "./fileBrowserTypes";
const empty: FileBrowserPage = { items: [], breadcrumbs: [] };
/** Only read state lives here; the provider owns files, writes and version checks. */
export function useFileBrowserQueries(
  adapter: FileBrowserAdapter,
  location: FileBrowserLocation,
  version: number,
) {
  const [data, setData] = useState(empty),
    [projects, setProjects] = useState<FileBrowserProject[]>([]);
  const [loading, setLoading] = useState(true),
    [loadError, setLoadError] = useState("");
  const [projectError, setProjectError] = useState(""),
    [projectsLoading, setProjectsLoading] = useState(true);
  useEffect(() => {
    const controller = new AbortController();
    setProjectError("");
    setProjectsLoading(true);
    void adapter
      .projects(controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) setProjects(value);
      })
      .catch((error) => {
        if (!controller.signal.aborted)
          setProjectError(`项目列表读取失败：${String(error)}`);
      })
      .finally(() => {
        if (!controller.signal.aborted) setProjectsLoading(false);
      });
    return () => controller.abort();
  }, [adapter, version]);
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setLoadError("");
    setData(empty);
    void adapter
      .browse(location, controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) setData(value);
      })
      .catch((error) => {
        if (!controller.signal.aborted) setLoadError(String(error));
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [adapter, location, version]);
  return { data, projects, loading, loadError, projectError, projectsLoading };
}
