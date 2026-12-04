/** Display/resource identities; these declarations do not grant access to other applications. */
export const workshopProjects = [
  {
    resource: "visual",
    app: "visual-workshop",
    title: "视觉创作工坊",
    list: "list_projects",
  },
  {
    resource: "thought",
    app: "thought-workshop",
    title: "思绪工坊",
    list: "knowledge_bases",
  },
  {
    resource: "presentation",
    app: "presentation-workshop",
    title: "演示工坊",
    list: "list_projects",
    paginated: true,
  },
  {
    resource: "galgame",
    app: "galgame-workshop",
    title: "Galgame 工坊",
    list: "list_projects",
  },
  {
    resource: "video",
    app: "video-editor",
    title: "视频剪辑工坊",
    list: "list_projects",
  },
  {
    resource: "motion_compositor",
    app: "motion-compositor",
    title: "特效制作工坊",
    list: "list_projects",
  },
  {
    resource: "annotation",
    app: "audio-annotation",
    title: "录音标注工坊",
    list: "list_projects",
  },
  {
    resource: "director",
    app: "director-desk",
    title: "导演台",
    list: "list_projects",
    paginated: true,
  },
  {
    resource: "interview",
    app: "interview-assistant",
    title: "面试助手",
    list: "list_interview_rooms",
  },
] as const;
