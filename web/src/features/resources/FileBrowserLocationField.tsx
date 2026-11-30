import type { ComponentProps } from "react";
import { Folder } from "lucide-react";
import { SearchableSelectField } from "@shared/ui/SearchableSelectField";

export function FileBrowserLocationField({
  title = "选择项目",
  placeholder = "选择项目",
  ...props
}: Omit<
  ComponentProps<typeof SearchableSelectField>,
  "contextLabel" | "icon"
>) {
  return (
    <SearchableSelectField
      {...props}
      title={title}
      placeholder={placeholder}
      contextLabel="文件管理"
      icon={<Folder size={17} aria-hidden />}
    />
  );
}
