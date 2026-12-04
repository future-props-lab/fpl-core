import type { Dispatch, SetStateAction } from "react";
import {
  Check,
  Eye,
  Download,
  Folder,
  Pencil,
  FolderInput,
  Trash2,
} from "lucide-react";
import type { FileBrowserItem, FileBrowserAdapter } from "./fileBrowserTypes";
import { kindNames, sizeLabel } from "./fileBrowserPresentation";
import {
  BrowserMenu as Menu,
  BrowserThumbnail as Thumbnail,
} from "./FileBrowserParts";
type Props = {
  item: FileBrowserItem;
  adapter: FileBrowserAdapter;
  selected: string[];
  picker?: boolean;
  multiple?: boolean;
  writable: boolean;
  busy: boolean;
  disabled?: boolean;
  openFolder: (item?: FileBrowserItem) => void;
  setSelected: Dispatch<SetStateAction<string[]>>;
  setPreview: (item: FileBrowserItem) => void;
  startEdit: (
    action: "rename" | "move" | "remove",
    item: FileBrowserItem,
  ) => void;
};
export function FileBrowserItemCard({
  item,
  adapter,
  selected,
  picker,
  multiple,
  writable,
  busy,
  disabled,
  openFolder,
  setSelected,
  setPreview,
  startEdit,
}: Props) {
  const selectedItem = selected.includes(item.key);
  return (
    <article
      key={item.key}
      data-file-key={item.key}
      className={`${item.type === "folder" ? "file-folder-item" : "file-asset-item"}${selectedItem ? " is-selected" : ""}`}
    >
      <button
        type="button"
        className="file-item-main"
        aria-label={
          item.type === "folder"
            ? `打开文件夹 ${item.name}`
            : `${picker ? "选择" : "预览"} ${item.name}`
        }
        aria-pressed={picker && item.type === "file" ? selectedItem : undefined}
        disabled={busy || disabled}
        onClick={() =>
          item.type === "folder"
            ? openFolder(item)
            : picker
              ? setSelected((keys) =>
                  multiple
                    ? keys.includes(item.key)
                      ? keys.filter((key) => key !== item.key)
                      : [...keys, item.key]
                    : [item.key],
                )
              : setPreview(item)
        }
      >
        <Thumbnail item={item} adapter={adapter} />
        <span className="file-item-copy">
          <strong title={item.name}>{item.name}</strong>
          <span className="file-item-tags">
            <small>
              {item.type === "folder" ? "文件夹" : kindNames[item.kind]}
            </small>
            {item.type === "file" && (
              <small>
                {item.name.includes(".")
                  ? item.name.split(".").pop()?.toUpperCase()
                  : item.mimeType.split("/").pop()}
              </small>
            )}
          </span>
          {item.type === "file" && (
            <span className="file-item-size">{sizeLabel(item.size)}</span>
          )}
        </span>
        {selectedItem && (
          <span className="browser-selection-check">
            <Check size={14} />
          </span>
        )}
      </button>
      <div className="file-item-footer">
        <small>
          {item.updatedAt
            ? new Date(item.updatedAt).toLocaleDateString("zh-CN")
            : ""}
        </small>
        {item.type === "file" && <small>{sizeLabel(item.size)}</small>}
      </div>
      <Menu label={`${item.name} 的更多操作`}>
        {item.type === "file" && (
          <>
            <button role="menuitem" onClick={() => setPreview(item)}>
              <Eye size={15} />
              预览
            </button>
            <a role="menuitem" href={item.contentUrl} download={item.name}>
              <Download size={15} />
              下载
            </a>
          </>
        )}
        {item.type === "folder" && (
          <button role="menuitem" onClick={() => openFolder(item)}>
            <Folder size={15} />
            打开文件夹
          </button>
        )}
        {writable && !picker && (
          <>
            {item.canRename && adapter.rename && (
              <button
                role="menuitem"
                disabled={busy}
                onClick={() => startEdit("rename", item)}
              >
                <Pencil size={15} />
                重命名
              </button>
            )}
            {item.canMove && adapter.move && (
              <button
                role="menuitem"
                disabled={busy}
                onClick={() => startEdit("move", item)}
              >
                <FolderInput size={15} />
                移动到…
              </button>
            )}
            {item.canRemove && adapter.remove && (
              <button
                role="menuitem"
                className="danger"
                disabled={busy}
                onClick={() => startEdit("remove", item)}
              >
                <Trash2 size={15} />
                {item.attachment
                  ? "从项目移除"
                  : item.type === "folder"
                    ? "删除空文件夹"
                    : item.source === "core"
                      ? "从文件管理移除"
                      : "移除文件"}
              </button>
            )}
          </>
        )}
      </Menu>
    </article>
  );
}
