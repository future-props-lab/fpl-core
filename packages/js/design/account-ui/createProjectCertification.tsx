/** @jsxRuntime automatic */
import { useLayoutEffect, useMemo, useRef } from "react";
import { ApiError } from "@fpl/http-errors";
import {
  ProjectCertification,
  type CertificationProject,
} from "./ProjectCertification";

type Props<Kind extends string> = {
  kind: Kind;
  project: CertificationProject;
  queryKey: readonly unknown[];
};

type CertificationHost<Kind extends string> = {
  useAccountId: () => string | null;
  useAccountPermission: (
    permission: "projects.certify" | "content.write",
  ) => boolean;
  useRequest: (props: Props<Kind>) => {
    cache: object;
    submit: (operationId: string) => Promise<void>;
    refresh: () => void;
  };
};

/** Bind once per host. The view serializes clicks; only a manual retry repeats a write. */
export function createProjectCertification<Kind extends string>({
  useAccountId,
  useAccountPermission,
  useRequest,
}: CertificationHost<Kind>) {
  function AuthorizedCertification(props: Props<Kind>) {
    const { project } = props;
    const { cache, submit, refresh } = useRequest(props);
    const operationId = useMemo(
      () => crypto.randomUUID(),
      [cache, project.id, project.revision, project.is_official],
    );
    const active = useRef<string | null>(null);
    useLayoutEffect(() => {
      active.current = operationId;
      return () => {
        active.current = null;
      };
    }, [operationId]);

    async function confirm() {
      if (active.current !== operationId) return;
      try {
        await submit(operationId);
      } catch (cause) {
        if (active.current !== operationId) return;
        if (cause instanceof ApiError && cause.status < 500) throw cause;
        // Preserve the originating list and operation ID after an unreadable response.
        refresh();
        throw new Error(
          "提交结果未确认，已请求刷新项目，请先核对当前标记；重试将使用原操作标识。",
        );
      }
      if (active.current === operationId) refresh();
    }

    return (
      <ProjectCertification
        key={operationId}
        project={project}
        onSubmit={confirm}
      />
    );
  }

  return function Certification(props: Props<Kind>) {
    const owner = useAccountId();
    const allowed = useAccountPermission("projects.certify");
    const writable = useAccountPermission("content.write");
    if (!owner || !allowed || !writable) return null;
    return (
      <AuthorizedCertification
        key={JSON.stringify([owner, props.kind])}
        {...props}
      />
    );
  };
}
