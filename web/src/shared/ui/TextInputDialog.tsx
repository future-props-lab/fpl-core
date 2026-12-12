import {
  TextInputDialog as SharedDialog,
  DialogLoadingContext,
} from "@fpl/controls/dialogs";
import type { ComponentProps } from "react";
import { LoadingState } from "./LoadingState";

export function TextInputDialog(props: ComponentProps<typeof SharedDialog>) {
  return (
    <DialogLoadingContext value={LoadingState}>
      <SharedDialog {...props} />
    </DialogLoadingContext>
  );
}
