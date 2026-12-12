/** @jsxRuntime automatic */
import "./project-create-recovery.css";

type Creation = {
  isPending: boolean;
  needsReview: boolean;
  confirmed: boolean;
  retry: () => void;
  abandon: () => void;
};

export function ProjectCreateRecovery({ create }: { create: Creation }) {
  if (!create.needsReview) return null;
  return (
    <div className="project-create-recovery">
      <p role="alert">
        {create.confirmed
          ? "项目已创建，暂时无法读取最新内容。重试只会重新读取。"
          : "上次创建的结果未确认，请先核对列表。重试会沿用上次的操作编号。"}
      </p>
      <div>
        <button
          type="button"
          disabled={create.isPending}
          onClick={create.retry}
        >
          {create.confirmed ? "重新读取项目" : "重试上次创建"}
        </button>
        <button
          type="button"
          disabled={create.isPending}
          onClick={create.abandon}
        >
          放弃重试
        </button>
      </div>
    </div>
  );
}
