export const autodlPresets = [
  {
    value: "minimax_h3_adl_int8",
    label: "H3极速生视频(质量高并发高)",
    description:
      "MiniMax H3 官方 INT8 非剪枝版权重，支持 1–6 张参考图、最多 3 段音频，生成 1–15 秒 768p 横竖屏视频。",
  },
  {
    value: "minimax_h3_zm_titi",
    label: "H3全自动角色动迁替换",
    description: "用一张角色图替换源视频中的角色，支持 5–25 秒。",
  },
  {
    value: "minimax_h3_zm_titim",
    label: "H3全自动多角色动迁替换",
    description: "用最多九张角色图替换源视频中的多个角色，支持 5–25 秒。",
  },
  {
    value: "minimax_h3_zm_nono",
    label: "H3多图多音频生视频(影视画质)",
    description: "MiniMax H3多图参考生成视频，最长支持15秒视频",
  },
  {
    value: "minimax_h3_zm_u30",
    label: "H3多图多音频生视频(超清画质)",
    description: "MiniMax H3多图参考生成视频，最长支持15秒视频",
  },
  {
    value: "minimax_h3_zm_u24",
    label: "H3多图多音频生视频(升级画质)",
    description: "MiniMax H3多图参考生成视频，最长支持15秒视频",
  },
  {
    value: "minimax_h3_zm_u08",
    label: "H3多图多音频生视频(高速版)",
    description: "MiniMax H3多图参考生成视频，最长支持15秒视频",
  },
  {
    value: "minimax_h3_image_audio_to_video_v2_15s",
    label: "H3多图多音频生视频15秒",
    description:
      "MiniMax H3多图多音频参考生视频，最长支持15秒视频，该工作流未做任何包装门槛较高，需精确控制提示词来使用",
  },
  {
    value: "minimax_h3_lightx2v_v5_15s",
    label: "H3多图生视频15秒",
    description: "MiniMax H3多图参考生成视频，最长支持15秒视频",
  },
  {
    value: "minimax_h3_image_audio_to_video_v2",
    label: "H3多图多音频生视频",
    description:
      "MiniMax H3多图多音频参考生视频，该工作流未做任何包装门槛较高，需精确控制提示词来使用",
  },
  {
    value: "minimax_h3_image_audio_to_video",
    label: "H3图生视频-音频同步(自动对口型)",
    description: "MiniMax H3图生视频-音频同步",
  },
  {
    value: "minimax_h3_lightx2v_v5",
    label: "H3多图参考生视频",
    description: "MiniMax H3多图参考生成视频",
  },
  {
    value: "minimax_h3_lightx2v_no_pic",
    label: "H3文生视频",
    description: "MiniMax H3文生视频",
  },
  {
    value: "minimax_h3_lightx2v",
    label: "H3首尾帧生成视频",
    description: "MiniMax H3首尾帧生视频",
  },
  {
    value: "wan2.2animate-v4-motion_retargeting",
    label: "动作迁移",
    description: "动作迁移",
  },
];
