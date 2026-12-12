/** @jsxRuntime automatic */
import { Component, type MouseEvent, type ReactNode } from "react";
import "./recovery.css";

type State = {
  summary: string | null;
  action: "reload" | "home" | null;
};

function errorSummary(value: unknown) {
  try {
    const text =
      typeof value === "string" ? value : (value as Error | null)?.message;
    if (typeof text === "string" && text) return text.slice(0, 500);
  } catch {
    // Thrown objects may have a message getter that also throws.
  }
  return "未知错误";
}

export class PageErrorBoundary extends Component<
  { children: ReactNode; onRecover: (home: boolean) => void },
  State
> {
  state: State = { summary: null, action: null };

  static getDerivedStateFromError(error: unknown): State {
    return { summary: errorSummary(error), action: null };
  }

  private confirm = (event: MouseEvent<HTMLButtonElement>) => {
    const { action } = this.state;
    if (!action || event.currentTarget.disabled) return;
    event.currentTarget.disabled = true;
    this.setState({ action: null });
    this.props.onRecover(action === "home");
  };

  render() {
    if (this.state.summary === null) return this.props.children;
    return (
      <section className="fpl-recovery" role="alert">
        <h1>页面暂时无法显示</h1>
        <p>
          页面运行出现错误。已保存的数据不受影响，未保存的修改可能需要恢复。
        </p>
        <details>
          <summary>错误摘要</summary>
          <pre>{this.state.summary}</pre>
        </details>
        {this.state.action ? (
          <>
            <p>此操作将离开当前页面。请确认可以放弃尚未保存的修改。</p>
            <button onClick={() => this.setState({ action: null })}>
              留在此页
            </button>
            <button key="confirm" onClick={this.confirm}>
              确认继续
            </button>
          </>
        ) : (
          <>
            <button onClick={() => this.setState({ action: "reload" })}>
              重新加载
            </button>
            <button onClick={() => this.setState({ action: "home" })}>
              返回首页
            </button>
          </>
        )}
      </section>
    );
  }
}
