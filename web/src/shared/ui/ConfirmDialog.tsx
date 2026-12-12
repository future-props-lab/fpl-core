import {
  ConfirmDialog as SharedDialog,
  DialogLoadingContext,
} from "@fpl/controls/dialogs";
import type { ComponentProps } from "react";
import { LoadingState } from "./LoadingState";

export function ConfirmDialog(props: ComponentProps<typeof SharedDialog>) {
  return (
    <DialogLoadingContext value={LoadingState}>
      <SharedDialog {...props} />
    </DialogLoadingContext>
  );
}
