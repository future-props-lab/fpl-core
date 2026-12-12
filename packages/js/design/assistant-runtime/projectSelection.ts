import { useLayoutEffect, useMemo, useRef, useState } from "react";
import type { Context } from "@fpl/core-ui/assistant-model";
import { readTabState, writeTabState } from "./tabState";

type SelectionInput = {
  owner: string;
  conversationId?: string;
  pageContexts: Context[];
  lastRunContexts: Context[];
  standalone: boolean;
};

const maxSelectedProjects = 20;

// Older history may omit identity fields. Never adopt an explicit foreign identity.
function belongsTo(context: Context, owner: string) {
  return (
    (context.userId == null || context.userId === owner) &&
    (context.accountId == null || context.accountId === owner)
  );
}

/** The host supplies the resource catalog, not its project queries or permissions. */
export function createProjectSelection<Resource extends string>(
  workshops: readonly { resource: Resource; app: string; title: string }[],
) {
  type Project = { resource: Resource; id: string; title: string };
  type Choice = { manual: Project[]; excluded: string[] };
  const projectKey = ({ resource, id }: Project) => `${resource}:${id}`;

  function clean(items: Project[]) {
    const distinct = new Map<string, Project>();
    for (const item of items) {
      if (
        !item ||
        typeof item.id !== "string" ||
        !item.id.trim() ||
        typeof item.title !== "string" ||
        !workshops.some(({ resource }) => resource === item.resource)
      )
        continue;
      distinct.set(projectKey(item), {
        resource: item.resource,
        id: item.id,
        title: item.title,
      });
      if (distinct.size === maxSelectedProjects) break;
    }
    return [...distinct.values()];
  }
  function readChoice(key: string): Choice | undefined {
    const saved = readTabState<Choice>(key);
    if (!Array.isArray(saved?.manual) || !Array.isArray(saved.excluded)) return;
    return {
      manual: clean(saved.manual),
      excluded: saved.excluded
        .filter((id) => typeof id === "string")
        .slice(-maxSelectedProjects),
    };
  }

  function projectFromContext(context: Context): Project | undefined {
    const workshop = workshops.find((item) =>
      context.projectResource
        ? item.resource === context.projectResource
        : context.path?.split("/")[2] === item.app,
    );
    if (workshop && typeof context.projectId === "string" && context.projectId)
      return {
        resource: workshop.resource,
        id: context.projectId,
        title:
          typeof context.title === "string" && context.title.trim()
            ? context.title
            : context.projectId,
      };
  }

  function selectedProjectContexts(
    page: Context[],
    projects: Project[],
    owner: string,
  ): Context[] {
    const byProject = new Map<string, Context>();
    const others = page.filter((context) => {
      if (!belongsTo(context, owner)) return false;
      const project = projectFromContext(context);
      if (!project) return true;
      byProject.set(projectKey(project), context);
      return false;
    });
    return [
      ...others,
      ...clean(projects).map((project) => ({
        windowId: 0,
        projectId: project.id,
        title: project.title,
        application: workshops.find(
          (item) => item.resource === project.resource,
        )?.title,
        focused: false,
        ...byProject.get(projectKey(project)),
        projectResource: project.resource,
        userId: owner,
        accountId: owner,
      })),
    ];
  }

  function useProjectSelection({
    owner,
    conversationId,
    pageContexts,
    lastRunContexts,
    standalone,
  }: SelectionInput) {
    const key = `amadeus-projects:${owner}:${conversationId ?? "new"}`;
    const [override, setOverride] = useState<{ key: string; choice: Choice }>();
    const saved = useMemo(() => readChoice(key), [key]);
    const choice = override?.key === key ? override.choice : saved;

    // An old picker must not write even when its original conversation has been reopened.
    const scope = useMemo(
      () => ({ owner, conversationId, standalone }),
      [owner, conversationId, standalone],
    );
    const active = useRef<typeof scope | null>(null);
    useLayoutEffect(() => {
      active.current = scope;
      return () => {
        active.current = null;
      };
    }, [scope]);

    const manual = new Map<string, Project>();
    const automatic = new Map<string, Project>();
    if (choice) {
      for (const project of choice.manual)
        manual.set(projectKey(project), project);
    } else {
      for (const context of lastRunContexts) {
        if (
          !context.projectResource ||
          (!standalone && context.windowId !== 0) ||
          !belongsTo(context, owner)
        )
          continue;
        const project = projectFromContext(context);
        if (project) manual.set(projectKey(project), project);
      }
    }
    for (const context of pageContexts) {
      if (!belongsTo(context, owner)) continue;
      const project = projectFromContext(context);
      if (project && !choice?.excluded.includes(projectKey(project)))
        automatic.set(projectKey(project), project);
    }
    const projects = [...new Map([...manual, ...automatic]).values()].slice(
      0,
      maxSelectedProjects,
    );
    function setProjects(items: Project[]) {
      if (active.current !== scope) return;
      const selected = clean(items);
      const previous = new Set(projects.map(projectKey));
      const next = new Set(selected.map(projectKey));
      const excluded = new Set(choice?.excluded);
      for (const id of automatic.keys()) {
        if (previous.has(id) && !next.has(id)) excluded.add(id);
      }
      for (const id of next) excluded.delete(id);
      const selection = {
        manual: selected.filter(
          (project) =>
            manual.has(projectKey(project)) ||
            !automatic.has(projectKey(project)),
        ),
        excluded: [...excluded].slice(-maxSelectedProjects),
      };
      setOverride({ key, choice: selection });
      writeTabState(key, selection);
    }
    return { projects, setProjects };
  }
  return {
    useProjectSelection,
    selectedProjectContexts,
    projectKey,
    maxSelectedProjects,
  };
}
