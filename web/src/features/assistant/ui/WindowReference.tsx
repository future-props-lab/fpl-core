import { X } from "lucide-react";
import { ResponsiveImage } from "../../../shared/ui/ResponsiveImage";
import type { Dispatch, SetStateAction } from "react";
import type { Reference } from "../model/protocol";
export function AssistantWindowReference({
  previewReference,
  setPreviewReference,
  locateReference,
}: {
  previewReference: Reference | null;
  setPreviewReference: Dispatch<SetStateAction<Reference | null>>;
  locateReference: (reference: Reference) => Promise<void>;
}) {
  return (
    <>
      {" "}
      {previewReference && (
        <div
          className="amadeus-reference-backdrop"
          role="presentation"
          onClick={() => setPreviewReference(null)}
        >
          <section
            className="amadeus-reference-detail"
            role="dialog"
            aria-label="引用详情"
            onClick={(event) => event.stopPropagation()}
          >
            <div>
              <strong>{previewReference.name}</strong>
              <button
                aria-label="关闭引用详情"
                onClick={() => setPreviewReference(null)}
              >
                <X size={16} />
              </button>
            </div>
            {previewReference.thumbnail && (
              <ResponsiveImage
                src={previewReference.thumbnail}
                alt={previewReference.name}
              />
            )}
            <p>
              {previewReference.application}
              {previewReference.value ? ` · ${previewReference.value}` : ""}
            </p>
            {(previewReference.windowId || previewReference.window_id) && (
              <button
                onClick={() => {
                  setPreviewReference(null);
                  void locateReference(previewReference);
                }}
              >
                定位来源
              </button>
            )}
          </section>
        </div>
      )}
    </>
  );
}
