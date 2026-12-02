import type { DialogProps } from "@mui/material";

/**
 * Returns an onClose handler for MUI Dialog that blocks backdropClick and
 * escapeKeyDown when the form has unsaved changes (isDirty === true).
 * Explicit "Cancel" or "Close" button clicks call onClose directly without a reason.
 */
export function guardDirtyClose(isDirty: boolean, onClose: () => void): NonNullable<DialogProps["onClose"]> {
  return (_event, reason) => {
    if (isDirty && (reason === "backdropClick" || reason === "escapeKeyDown")) {
      return;
    }
    onClose();
  };
}
