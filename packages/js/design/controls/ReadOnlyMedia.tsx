/** @jsxRuntime automatic */
import { useState, type ComponentType } from "react";

type Media = { path: string; kind: string; name: string };
type Asset = Media & { id: string };
type ListProps = { items: readonly Asset[] };

export function createReadOnlyMedia<Progress>({
  useAccountId,
  useApiBlobUrl,
  LoadingState,
  ImagePreview,
}: {
  useAccountId: () => string | null;
  useApiBlobUrl: (path: string | null) => {
    loading: boolean;
    url: string;
    error: Error | null;
    progress?: Progress;
  };
  LoadingState: ComponentType<{
    label: string;
    variant: "region";
    progress?: Progress;
  }>;
  ImagePreview: ComponentType<{ src: string; size: 1280; alt: string }>;
}) {
  function Preview({ path, kind, name }: Media) {
    const media = useApiBlobUrl(kind === "image" ? null : path);
    if (kind === "image")
      return (
        <div>
          <ImagePreview src={path} size={1280} alt={name} />
          <p>
            <a className="btn small" href={path} download={name}>
              下载原图
            </a>
          </p>
        </div>
      );
    if (media.loading)
      return (
        <LoadingState
          label="正在加载素材…"
          variant="region"
          progress={media.progress}
        />
      );
    if (media.error) return <p role="alert">{media.error.message}</p>;
    if (!media.url) return null;
    return (
      <div>
        {kind === "video" ? (
          <video
            src={media.url}
            controls
            preload="metadata"
            aria-label={name}
          />
        ) : kind === "audio" ? (
          <audio
            src={media.url}
            controls
            preload="metadata"
            aria-label={name}
          />
        ) : (
          <p>{name}</p>
        )}
        <p>
          <a className="btn small" href={media.url} download={name}>
            下载素材
          </a>
        </p>
      </div>
    );
  }

  function ReadOnlyMedia(props: Media) {
    const account = useAccountId();
    return account ? (
      <Preview
        key={JSON.stringify([account, props.path, props.kind])}
        {...props}
      />
    ) : null;
  }

  function AssetList({ items }: ListProps) {
    const [selected, setSelected] = useState<Asset | null>(null);
    const asset =
      selected &&
      items.find(
        (item) =>
          item.id === selected.id &&
          item.path === selected.path &&
          item.kind === selected.kind,
      );
    if (selected && !asset) setSelected(null);
    return (
      <section>
        <h2>已有素材</h2>
        <div className="readonly-collection">
          {items.map((item) => (
            <button
              className="readonly-card"
              key={item.id}
              type="button"
              onClick={() => setSelected(item)}
            >
              <strong>{item.name}</strong>
              <small>预览与下载</small>
            </button>
          ))}
        </div>
        {asset ? (
          <article>
            <h3>{asset.name}</h3>
            <ReadOnlyMedia
              path={asset.path}
              kind={asset.kind}
              name={asset.name}
            />
          </article>
        ) : null}
      </section>
    );
  }

  function ReadOnlyAssetList(props: ListProps) {
    const account = useAccountId();
    return account ? <AssetList key={account} {...props} /> : null;
  }
  return { ReadOnlyMedia, ReadOnlyAssetList };
}
