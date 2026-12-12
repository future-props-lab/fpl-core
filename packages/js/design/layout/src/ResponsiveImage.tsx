import {
  useState,
  type ComponentType,
  type ImgHTMLAttributes,
  type ReactNode,
} from "react";

export function ResponsiveImage({
  fallback,
  image,
  ...props
}: ImgHTMLAttributes<HTMLImageElement> & {
  fallback?: ReactNode;
  image?: ComponentType<ImgHTMLAttributes<HTMLImageElement>>;
}) {
  const Image = image ?? "img";
  const source = props.src ?? "";
  const [failedSource, setFailedSource] = useState<string>();
  if (fallback !== undefined && failedSource === source) return <>{fallback}</>;
  return (
    <Image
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
