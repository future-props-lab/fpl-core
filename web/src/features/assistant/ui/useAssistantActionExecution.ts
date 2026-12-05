import { useEffect, useMemo, useRef, useState } from "react";
import type {
  ActionExecutionPort,
  ActionExecutionScope,
  ActionExecutionState,
  ApprovalTransport,
} from "../application/approval";

type ActionIdentity = Pick<ActionExecutionScope, "conversationId" | "actionId">;
const same = (a: ActionIdentity, b: ActionIdentity) =>
  a.conversationId === b.conversationId && a.actionId === b.actionId;

/** Account-owned UI observation only. Neither unmount nor selection cancels a job. */
export function useAssistantActionExecution(
  owner: string,
  transport: ApprovalTransport,
) {
  const ownerRef = useRef(owner);
  ownerRef.current = owner;
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const activeActionRef = useMemo<ActionExecutionPort["activeActionRef"]>(
    () => ({ current: null }),
    [owner],
  );
  const cancellations = useMemo(() => new Set<string>(), [owner]);
  const [state, setState] = useState<{
    owner: string;
    execution: ActionExecutionState;
  } | null>(null);
  const current = () => mounted.current && ownerRef.current === owner;
  const update = (
    scope: ActionExecutionScope,
    change: (value: ActionExecutionState) => ActionExecutionState,
  ) => {
    if (!current()) return;
    setState((previous) =>
      previous?.owner === owner && same(previous.execution, scope)
        ? { owner, execution: change(previous.execution) }
        : previous,
    );
  };
  const start: ActionExecutionPort["start"] = (scope) => {
    if (current())
      setState({
        owner,
        execution: {
          ...scope,
          status: "running",
          output: "",
          cancelling: false,
        },
      });
  };
  const append: ActionExecutionPort["append"] = (scope, text) => {
    update(scope, (value) => ({ ...value, output: value.output + text }));
  };
  const settle: ActionExecutionPort["settle"] = (scope, status, output) => {
    update(scope, (value) => ({
      ...value,
      status,
      cancelling: false,
      output: output ?? value.output,
    }));
  };
  const cancel = async (scope: ActionExecutionScope) => {
    const key = JSON.stringify([scope.conversationId, scope.actionId]);
    if (!current() || cancellations.has(key)) return;
    cancellations.add(key);
    setState((previous) => ({
      owner,
      execution: {
        ...(previous?.owner === owner && same(previous.execution, scope)
          ? previous.execution
          : { ...scope, status: "running", output: "" }),
        cancelling: true,
        cancelError: undefined,
      },
    }));
    try {
      // Explicit user intent only. It never targets the parent run or a PID.
      const result = await transport.cancel(scope);
      if (result.id !== scope.actionId)
        throw new Error("停止回执不属于当前操作，请核对原记录。");
      const observing =
        activeActionRef.current && same(activeActionRef.current, scope);
      // A local stream can still deliver its final tail after this response.
      // Its end/reconciliation replaces the buffer with the full receipt;
      // inserting that receipt now would append the same tail twice.
      update(scope, (value) => ({
        ...value,
        status: result.status,
        cancelling: false,
        output: observing
          ? value.output
          : typeof result.result?.output === "string"
            ? result.result.output
            : value.output,
      }));
    } catch (error) {
      update(scope, (value) => ({
        ...value,
        cancelling: false,
        cancelError:
          error instanceof Error
            ? error.message
            : "停止操作未确认，请核对原回执。",
      }));
    } finally {
      cancellations.delete(key);
    }
  };
  return {
    activeActionRef,
    start,
    append,
    settle,
    cancel,
    state: state?.owner === owner ? state.execution : null,
  };
}
