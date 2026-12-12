import { createBlobHooks } from "@fpl/transfer/react";
import { fetchApiBlob } from "@platform/api/client";

export const { useApiBlobUrl } = createBlobHooks({
  readBlob: fetchApiBlob,
});
