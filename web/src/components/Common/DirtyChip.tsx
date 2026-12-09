import { Chip } from "@mui/material";

interface DirtyChipProps {
  isDirty: boolean;
}

export default function DirtyChip({ isDirty }: DirtyChipProps) {
  if (!isDirty) return null;

  return (
    <Chip
      size="small"
      label="Dirty"
      title="Form has unsaved changes"
      sx={{
        height: 22,
        fontSize: "0.72rem",
        fontWeight: 700,
        bgcolor: "#FEF3C7",
        color: "#B45309",
        border: "1px solid #FDE68A",
        flexShrink: 0,
      }}
    />
  );
}
