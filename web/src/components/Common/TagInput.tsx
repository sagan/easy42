import React, { useState } from "react";
import { Autocomplete, Chip, TextField, type SxProps, type Theme } from "@mui/material";

export interface TagInputProps {
  /** Selected tags */
  value: string[];
  /** Callback invoked with the updated, deduplicated tag list */
  onChange: (tags: string[]) => void;
  /** Existing tags to suggest in the dropdown */
  options: readonly string[];
  label?: string;
  placeholder?: string;
  helperText?: React.ReactNode;
  size?: "small" | "medium";
  fullWidth?: boolean;
  disabled?: boolean;
  sx?: SxProps<Theme>;
}

/** Normalize raw tag strings (splitting commas, trimming, and deduplicating while preserving order). */
export function normalizeTags(raw: readonly string[]): string[] {
  const result: string[] = [];
  const seen = new Set<string>();
  for (const entry of raw) {
    for (const part of entry.split(",")) {
      const trimmed = part.trim();
      if (trimmed && !seen.has(trimmed)) {
        seen.add(trimmed);
        result.push(trimmed);
      }
    }
  }
  return result;
}

export default function TagInput({
  value,
  onChange,
  options,
  label = "Tags",
  placeholder = "Select or type tags...",
  helperText,
  size = "small",
  fullWidth = true,
  disabled = false,
  sx,
}: TagInputProps) {
  const [inputValue, setInputValue] = useState("");

  const commitText = (text: string) => {
    const trimmed = text.trim();
    if (!trimmed) return;
    const next = normalizeTags([...value, trimmed]);
    if (next.length !== value.length || next.some((t, i) => t !== value[i])) {
      onChange(next);
    }
  };

  return (
    <Autocomplete<string, true, false, true>
      multiple
      freeSolo
      filterSelectedOptions
      options={options}
      value={value}
      inputValue={inputValue}
      disabled={disabled}
      fullWidth={fullWidth}
      size={size}
      sx={sx}
      onChange={(_, newValue) => {
        onChange(normalizeTags(newValue));
        setInputValue("");
      }}
      onInputChange={(_, newInputValue, reason) => {
        if (reason === "reset") {
          setInputValue("");
          return;
        }
        if (reason === "input" && newInputValue.includes(",")) {
          const parts = newInputValue.split(",");
          const trailing = parts.pop() ?? "";
          const toAdd = parts.join(",");
          if (toAdd.trim()) {
            commitText(toAdd);
          }
          setInputValue(trailing.trimStart());
          return;
        }
        setInputValue(newInputValue);
      }}
      renderValue={(tagValue, getTagProps) =>
        tagValue.map((option, index) => {
          const { key, ...tagProps } = getTagProps({ index });
          return (
            <Chip
              key={key}
              label={`#${option}`}
              size="small"
              {...tagProps}
              sx={{
                height: 22,
                fontSize: "0.72rem",
                fontWeight: 600,
                backgroundColor: "rgba(8, 145, 178, 0.08)",
                color: "#0891B2",
                border: "1px solid rgba(8, 145, 178, 0.25)",
                "& .MuiChip-deleteIcon": {
                  color: "rgba(8, 145, 178, 0.65)",
                  fontSize: 15,
                  "&:hover": {
                    color: "#0E7490",
                  },
                },
              }}
            />
          );
        })
      }
      renderInput={(params) => (
        <TextField
          {...params}
          label={label}
          placeholder={value.length === 0 ? placeholder : ""}
          helperText={helperText}
          size={size}
          onBlur={() => {
            if (inputValue.trim()) {
              commitText(inputValue);
              setInputValue("");
            }
          }}
        />
      )}
    />
  );
}
