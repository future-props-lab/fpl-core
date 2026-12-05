import { useState, type ImgHTMLAttributes, type ReactNode } from "react";

export function ResponsiveImage({
  fallback,
  ...props
}: ImgHTMLAttributes<HTMLImageElement> & { fallback?: ReactNode }) {
  const source = props.src ?? "";
  const [failedSource, setFailedSource] = useState<string>();
  if (fallback !== undefined && failedSource === source) return <>{fallback}</>;
  return (
    <img
      {...props}
      key={source}
      onError={(event) => {
        props.onError?.(event);
        if (fallback !== undefined && !event.defaultPrevented)
          setFailedSource(source);
      }}
    />
  );
}
