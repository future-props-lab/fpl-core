import {
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type PointerEvent,
} from "react";
import { Check, Search, X } from "lucide-react";
import styles from "./searchable-select-field.css?inline";

export type SearchableSelectOption = {
  value: string;
  label: string;
  description?: string;
};

export function SearchableSelectField({
  label,
  title = "选择内容",
  contextLabel = "选择内容",
  icon = <Search size={17} aria-hidden />,
  value,
  options,
  onChange,
  disabled,
  loading,
  error,
  onRetry,
  placeholder = "请选择",
}: {
  label: string;
  title?: string;
  contextLabel?: string;
  icon?: ReactNode;
  value: string;
  options: SearchableSelectOption[];
  onChange: (value: string) => void;
  disabled?: boolean;
  loading?: boolean;
  error?: string;
  onRetry?: () => void;
  placeholder?: string;
}) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const current = options.find((option) => option.value === value);
  return (
    <div className="searchable-select-field">
      <style>{styles}</style>
      <button
        ref={trigger}
        type="button"
        className="searchable-select-trigger"
        aria-label={label}
        aria-haspopup="dialog"
        title={current?.label ?? placeholder}
        disabled={disabled}
        onClick={() => setOpen(true)}
      >
        {icon}
        <span>{current?.label ?? placeholder}</span>
        <Search size={14} aria-hidden />
      </button>
      {open && (
        <SelectionDialog
          title={title}
          contextLabel={contextLabel}
          icon={icon}
          value={value}
          options={options}
          loading={loading}
          error={error}
          onRetry={onRetry}
          onClose={() => {
            setOpen(false);
          }}
          onChange={onChange}
        />
      )}
    </div>
  );
}

function SelectionDialog({
  title,
  contextLabel,
  icon,
  value,
  options,
  loading,
  error,
  onRetry,
  onChange,
  onClose,
}: {
  title: string;
  contextLabel: string;
  icon: ReactNode;
  value: string;
  options: SearchableSelectOption[];
  loading?: boolean;
  error?: string;
  onRetry?: () => void;
  onChange: (value: string) => void;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const backdropDown = useRef(false);
  const name = useId();
  const [query, setQuery] = useState("");
  const [selection, setSelection] = useState(value);
  const selected = options.find((option) => option.value === selection);
  const normalized = query.trim().toLocaleLowerCase();
  const matches = options.filter((option) =>
    `${option.label} ${option.description ?? ""}`
      .toLocaleLowerCase()
      .includes(normalized),
  );
  useEffect(() => {
    const element = dialog.current;
    const opener = document.activeElement as HTMLElement | null;
    element?.showModal();
    input.current?.focus();
    return () => {
      element?.close();
      if (opener?.isConnected) opener.focus();
    };
  }, []);
  const outside = (event: PointerEvent<HTMLDialogElement>) => {
    const rect = event.currentTarget.getBoundingClientRect();
    return (
      event.target === event.currentTarget &&
      (event.clientX < rect.left ||
        event.clientX > rect.right ||
        event.clientY < rect.top ||
        event.clientY > rect.bottom)
    );
  };
  return (
    <dialog
      ref={dialog}
      className="searchable-select-dialog"
      aria-label={title}
      onCancel={(event) => {
        event.preventDefault();
        event.stopPropagation();
        onClose();
      }}
      onPointerDown={(event) => {
        backdropDown.current = outside(event);
      }}
      onPointerUp={(event) => {
        if (backdropDown.current && outside(event)) onClose();
        backdropDown.current = false;
      }}
    >
      <header>
        <div>
          <span>{contextLabel}</span>
          <h2>{title}</h2>
        </div>
        <button type="button" aria-label={`关闭${title}`} onClick={onClose}>
          <X size={18} aria-hidden />
        </button>
      </header>
      <label className="searchable-select-search">
        <Search size={17} aria-hidden />
        <input
          ref={input}
          type="search"
          aria-label={`搜索${title.replace(/^选择/, "")}`}
          placeholder="输入名称搜索…"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
      </label>
      <div
        className="searchable-select-results"
        role="radiogroup"
        aria-label={title}
        aria-busy={loading}
      >
        {loading && <p role="status">正在读取…</p>}
        {error && (
          <div className="searchable-select-error" role="alert">
            <p>{error}</p>
            {onRetry && (
              <button type="button" onClick={onRetry}>
                重试
              </button>
            )}
          </div>
        )}
        {!loading && !error && !matches.length && (
          <p role="status">
            {normalized ? "没有匹配的结果，请换个名称搜索。" : "暂无可选内容。"}
          </p>
        )}
        {matches.map((option) => (
          <label
            key={option.value}
            className="searchable-select-option"
            data-selected={selection === option.value}
          >
            <input
              type="radio"
              name={name}
              value={option.value}
              aria-label={option.label}
              checked={selection === option.value}
              onChange={() => setSelection(option.value)}
            />
            <span className="searchable-select-icon">{icon}</span>
            <span className="searchable-select-copy">
              <strong>{option.label}</strong>
              {option.description && <small>{option.description}</small>}
            </span>
            {selection === option.value && <Check size={17} aria-hidden />}
          </label>
        ))}
      </div>
      <footer>
        <span aria-live="polite">
          {selected ? `已选：${selected.label}` : `${matches.length} 个可选项`}
        </span>
        <div>
          <button type="button" onClick={onClose}>
            取消
          </button>
          <button
            type="button"
            className="primary"
            disabled={!selected}
            onClick={() => {
              if (!selected) return;
              onChange(selected.value);
              onClose();
            }}
          >
            确认选择
          </button>
        </div>
      </footer>
    </dialog>
  );
}
