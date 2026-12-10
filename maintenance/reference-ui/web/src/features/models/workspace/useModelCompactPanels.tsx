import { useState } from "react";
import { CompactPanelTabs } from "@shared/ui/CompactPanelTabs";
import "./model-compact-panels.css";

export function useModelCompactPanels(kind: "generation" | "transcription") {
  void kind;
  const [panel, setPanel] = useState("result");
  return {
    panel,
    setPanel,
    tabs: (
      <CompactPanelTabs
        label="测试工作区面板"
        value={panel}
        onChange={setPanel}
        options={[
          {
            value: "result",
            label: "测试结果",
          },
          { value: "settings", label: "参数与资源" },
          { value: "history", label: "历史记录" },
        ]}
      />
    ),
  };
}
