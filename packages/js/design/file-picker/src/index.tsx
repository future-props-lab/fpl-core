import { useState } from "react";
import { FileBrowserPicker } from "./FileBrowser";
import type { FileBrowserAdapter, FileBrowserItem } from "./fileBrowserTypes";
export {
  createFileBrowserAdapter,
  browserFile,
  browserJson,
  documentAssetIds,
  referencedBrowserFiles,
  referencedBrowserFileIds,
} from "./fileBrowserAdapter";
export { SharedFileBrowser } from "./FileBrowser";
export type { SharedFileBrowserProps } from "./FileBrowser";
export { readBrowserFile } from "./fileBrowserTypes";
export type {
  FileBrowserAdapter,
  FileBrowserScope,
  FileBrowserItem,
  FileBrowserLocation,
  FileBrowserPage,
  FileBrowserProject,
  FileRequest,
  FileRequest as BrowserFileRequest,
  NativeProjectFiles,
} from "./fileBrowserTypes";
export type ProductFilePickerProps = {
  adapter: FileBrowserAdapter;
  projectId?: string;
  accept?: string;
  disabled?: boolean;
  onChoose?: (file: File, signal: AbortSignal) => Promise<unknown> | void;
  label?: string;
  multiple?: boolean;
  onSelect?: (
    items: FileBrowserItem[],
    signal: AbortSignal,
  ) => Promise<unknown> | void;
};
/** Uses only the provider-owned FileBrowser contract; no legacy HTTP discovery. */
export function ProductFilePicker({
  adapter,
  projectId,
  accept,
  disabled,
  onChoose,
  label = "选择素材",
  multiple,
  onSelect,
}: ProductFilePickerProps) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" disabled={disabled} onClick={() => setOpen(true)}>
        {label}
      </button>
      {open && (
        <FileBrowserPicker
          adapter={adapter}
          projectId={projectId}
          accept={accept}
          disabled={disabled}
          multiple={multiple}
          onChoose={onChoose}
          onSelect={onSelect}
          close={() => setOpen(false)}
        />
      )}
    </>
  );
}
