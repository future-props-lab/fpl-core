import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  CheckCircle2,
  CircleAlert,
  Clock3,
  File,
  Image,
  Loader2,
  MessageSquare,
  Music2,
  Video,
} from "lucide-react";
import { useAccountId } from "@platform/auth/AccountAccess";
import { fetchApiBlob } from "@platform/api/client";

export type StudioMedia = { id: string; name: string; mime_type: string; byte_size?: number };
export type StudioTask = {
  id: string;
  status: string;
  text: string;
  created_at?: string;
  request: {
    request_id: string;
    prompt: string;
    capability: string;
    [key: string]: unknown;
  };
  result: { resources?: StudioMedia[]; artifacts?: unknown[] } | null;
  error: { message: string } | null;
  can_resume: boolean;
};
export const studioStatusLabel: Record<string, string> = {
  queued: "排队中",
  running: "执行中",
  processing: "执行中",
  completed: "已完成",
  failed: "失败",
  cancelled: "已取消",
  interrupted: "结果待核对",
  recoverable: "可核对",
  waiting_input: "等待补充输入",
  waiting_auth: "等待授权",
};
export function CapabilityIcon({
  capability,
  size = 18,
}: {
  capability: string;
  size?: number;
}) {
  const Icon =
    capability === "image_generation" || capability === "vision"
      ? Image
      : capability === "video_generation"
        ? Video
        : capability.includes("audio") || capability.includes("speech")
          ? Music2
          : MessageSquare;
  return <Icon size={size} aria-hidden="true" />;
}
export function TaskStatus({ status }: { status: string }) {
  const Icon =
    status === "completed"
      ? CheckCircle2
      : ["running", "processing"].includes(status)
        ? Loader2
        : ["failed", "interrupted", "recoverable"].includes(status)
          ? CircleAlert
          : Clock3;
  return (
    <span className="studio-task-status" data-status={status}>
      <Icon size={13} aria-hidden="true" />
      {studioStatusLabel[status] ?? status}
    </span>
  );
}
/** Resource bytes remain behind the account's authenticated request adapter. */
export function StudioResource({
  media,
  thumbnail = false,
}: {
  media: StudioMedia;
  thumbnail?: boolean;
}) {
  const account = useAccountId();
  const previewable = /^(image|audio|video)\//.test(media.mime_type);
  const blob = useQuery({
    queryKey: ["model-studio-resource", account, media.id],
    queryFn: () =>
      fetchApiBlob(`/v1/resources/${encodeURIComponent(media.id)}/content`),
    enabled:
      previewable && (!thumbnail || media.mime_type.startsWith("image/")),
    staleTime: Infinity,
    retry: false,
  });
  const [url, setUrl] = useState("");
  useEffect(() => {
    if (!blob.data) {
      setUrl("");
      return;
    }
    const next = URL.createObjectURL(blob.data);
    setUrl(next);
    return () => URL.revokeObjectURL(next);
  }, [blob.data]);
  if (thumbnail && !url)
    return (
      <span className="studio-file-icon">
        <CapabilityIcon
          capability={
            media.mime_type.startsWith("video/")
              ? "video_generation"
              : media.mime_type.startsWith("audio/")
                ? "audio_generation"
                : "image_generation"
          }
          size={21}
        />
      </span>
    );
  if (!previewable)
    return (
      <div className="studio-file-result">
        <File size={30} />
        <span>{media.name}</span>
      </div>
    );
  if (blob.error)
    return (
      <p className="studio-preview-error">
        预览暂不可用，仍可尝试下载原文件。
        <button type="button" onClick={() => void blob.refetch()}>
          重试预览
        </button>
      </p>
    );
  if (!url)
    return (
      <span className="studio-preview-loading" role="status">
        <Loader2 size={20} />
        {!thumbnail && "正在载入结果…"}
      </span>
    );
  if (media.mime_type.startsWith("image/"))
    return (
      <img
        className={
          thumbnail ? "studio-resource-thumbnail" : "studio-resource-image"
        }
        src={url}
        alt={media.name}
      />
    );
  if (media.mime_type.startsWith("video/"))
    return (
      <video
        className="studio-resource-video"
        src={url}
        controls
        preload="metadata"
      />
    );
  return (
    <div className="studio-audio-result">
      <Music2 size={40} aria-hidden="true" />
      <span>{media.name}</span>
      <audio src={url} controls preload="metadata" />
    </div>
  );
}
