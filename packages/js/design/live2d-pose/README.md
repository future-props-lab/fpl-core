# @fpl/live2d-pose

这个 TypeScript 包计算 FPL Live2D 角色的参数、顶点和镜头区域，无运行时依赖。调用方负责读取并校验模型、选择状态绑定、提供时钟、加载纹理及渲染。包内不访问页面、网络、宿主服务、资源地址或账号。

## 接入

六工坊使用 `file:../.runtime/core-source/packages/js/design/live2d-pose`。构建工具需支持 TypeScript 源码入口及相对导入的 `.ts` 扩展名。六工坊由 Vite 编译。Node 24 不会直接擦除 `node_modules` 下的类型，Node 消费方也需要先编译或打包。以下示例使用已校验的模型、动作和表情。

```ts
import {
  evaluate, motionPose, viewCamera,
  type CharacterDocument, type Motion,
} from "@fpl/live2d-pose";

function frame(
  model: CharacterDocument,
  motion: Motion,
  expressionId: string,
  elapsedMs: number,
  idleClockMs: number,
) {
  const pose = motionPose(model, { motion, expressionId }, elapsedMs, idleClockMs);
  return {
    parts: evaluate(model, pose.values, pose.rotations).parts,
    camera: viewCamera(model, "stage", 360, 720),
  };
}
```

- `motionPose` 的第三个参数是当前动作经过的毫秒数。第四个参数是独立待机时钟，传入 0 仍会计算待机。省略它时返回静态帧，循环动作取首帧，`playback: "onceHold"` 取末帧。
- `parameterValues` 按默认值、表情、动作轨道和显式覆盖的顺序采样，最后限制参数范围。`idlePose` 跳过已由动作或表情接管的参数。
- `blendParameters` 按 0 到 1 的进度混合参数。应用决定过渡时长。`evaluate` 计算骨骼蒙皮及变形器层级，返回按绘制顺序排列的部件，不修改输入文档。
- `viewCamera` 保留头像镜头。舞台镜头横向居中裁剪，纵向底部对齐。视口尚无尺寸时保留原镜头。

## 格式与验证

`modelSchema.ts` 是从六工坊原 `web/src/shared/live2d/modelSchema.ts` 逐字节迁入的同一份格式声明。文件头标注的历史生成器没有随这些仓库迁入。保留快照的 SHA-256 为 `a7fcf284a0bc1ae847a7170b0587a1f1f976f744eae6eeac4adb97fc1939c226`。变更格式时需先核对提供方契约和现有资产。

在 Core 根目录使用 Node 24 运行 `node --test tests/live2d-pose.test.mjs`。数值回归覆盖参数优先级、动作终点、待机、变形链、权重混合、空绑定及镜头裁剪。
