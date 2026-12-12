import {
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import * as Tooltip from "@radix-ui/react-tooltip";
import { useSelectPopover } from "./useSelectPopover";

export { useSelectPopover };

export type SelectOption = {
  value: string;
  label: string;
  description?: string;
  disabled?: boolean;
  swatch?: string;
  icon?: ReactNode;
};

function Chevron({ open }: { open: boolean }) {
  return (
    <svg
      className={`select-chevron${open ? " open" : ""}`}
      viewBox="0 0 14 14"
      aria-hidden="true"
    >
      <path d="m3 5 4 4 4-4" />
    </svg>
  );
}

export function CustomSelect({
  value,
  options,
  onChange,
  ariaLabel,
  ariaInvalid,
  disabled = false,
  className = "",
  leadingIcon,
  placeholder = "请选择",
  showChevron = true,
  escapeClipping = true,
  menuMinWidth = 180,
  renderOption,
  tooltip,
}: {
  value: string;
  options: SelectOption[];
  onChange: (value: string) => void;
  ariaLabel: string;
  ariaInvalid?: boolean;
  disabled?: boolean;
  className?: string;
  leadingIcon?: ReactNode;
  placeholder?: string;
  showChevron?: boolean;
  escapeClipping?: boolean;
  menuMinWidth?: number;
  renderOption?: (option: SelectOption) => ReactNode;
  tooltip?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const [tooltipOpen, setTooltipOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(-1);
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  useSelectPopover(open && escapeClipping, trigger, menu, 280, menuMinWidth);
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const listId = useId();
  const selected = options.find((option) => option.value === value);

  const firstEnabledIndex = () =>
    options.findIndex((option) => !option.disabled);
  const lastEnabledIndex = () => {
    for (let index = options.length - 1; index >= 0; index -= 1) {
      if (!options[index]?.disabled) return index;
    }
    return -1;
  };
  const selectedIndex = options.findIndex(
    (option) => option.value === value && !option.disabled,
  );

  const openMenu = (preferredIndex = selectedIndex) => {
    const nextIndex =
      preferredIndex >= 0 ? preferredIndex : firstEnabledIndex();
    setActiveIndex(nextIndex);
    setOpen(true);
  };

  const closeMenu = (restoreFocus = false) => {
    setOpen(false);
    setActiveIndex(-1);
    if (restoreFocus) trigger.current?.focus();
  };

  const moveActive = (direction: 1 | -1) => {
    if (!options.length) return;
    let next = activeIndex;
    for (let attempt = 0; attempt < options.length; attempt += 1) {
      next = (next + direction + options.length) % options.length;
      if (!options[next]?.disabled) {
        setActiveIndex(next);
        return;
      }
    }
  };

  const choose = (index: number) => {
    const option = options[index];
    if (!option || option.disabled) return;
    onChange(option.value);
    closeMenu(true);
  };

  const handleListKeyDown = (event: KeyboardEvent) => {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      moveActive(event.key === "ArrowDown" ? 1 : -1);
    } else if (event.key === "Home" || event.key === "End") {
      event.preventDefault();
      setActiveIndex(
        event.key === "Home" ? firstEnabledIndex() : lastEnabledIndex(),
      );
    } else if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      choose(activeIndex);
    } else if (event.key === "Escape") {
      event.preventDefault();
      closeMenu(true);
    }
  };

  useEffect(() => {
    if (!open) return;
    const close = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) {
        setOpen(false);
        setActiveIndex(-1);
      }
    };
    document.addEventListener("pointerdown", close, true);
    return () => document.removeEventListener("pointerdown", close, true);
  }, [open]);

  useEffect(() => {
    if (open && activeIndex >= 0) optionRefs.current[activeIndex]?.focus();
  }, [activeIndex, open]);

  const triggerButton = (
      <button
        ref={trigger}
        type="button"
        role="combobox"
        className="custom-select-trigger"
        aria-label={ariaLabel}
        aria-invalid={ariaInvalid || undefined}
        title={tooltip ? undefined : selected?.label}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={listId}
        disabled={disabled}
        aria-activedescendant={
          open && activeIndex >= 0
            ? `${listId}-option-${activeIndex}`
            : undefined
        }
        onClick={() => (open ? closeMenu() : openMenu())}
        onKeyDown={(event) => {
          if (event.key === "ArrowDown" || event.key === "ArrowUp") {
            event.preventDefault();
            const boundary =
              event.key === "ArrowDown"
                ? firstEnabledIndex()
                : lastEnabledIndex();
            openMenu(selectedIndex >= 0 ? selectedIndex : boundary);
          } else if (event.key === "Home" || event.key === "End") {
            event.preventDefault();
            openMenu(
              event.key === "Home" ? firstEnabledIndex() : lastEnabledIndex(),
            );
          } else if (event.key === "Enter" || event.key === " ") {
            event.preventDefault();
            if (open) choose(activeIndex);
            else openMenu();
          } else if (event.key === "Escape" && open) {
            event.preventDefault();
            closeMenu(true);
          }
        }}
      >
        <span className="custom-select-trigger-content">
          {selected?.icon ?? leadingIcon}
          {selected && renderOption ? (
            renderOption(selected)
          ) : (
            <span>{selected?.label ?? placeholder}</span>
          )}
        </span>
        {showChevron ? <Chevron open={open} /> : null}
      </button>
  );

  return (
    <div className={`custom-select ${className}`} ref={root}>
      {tooltip ? <Tooltip.Provider delayDuration={350}>
        <Tooltip.Root open={tooltipOpen && !open} onOpenChange={setTooltipOpen}>
          <Tooltip.Trigger asChild>{triggerButton}</Tooltip.Trigger>
          <Tooltip.Portal>
            <Tooltip.Content className="custom-select-tooltip" side="top" align="start" sideOffset={8} collisionPadding={12}>
              {tooltip}
            </Tooltip.Content>
          </Tooltip.Portal>
        </Tooltip.Root>
      </Tooltip.Provider> : triggerButton}
      {open ? (
        <div
          ref={menu}
          popover={escapeClipping ? "manual" : undefined}
          className="custom-select-menu"
          id={listId}
          role="listbox"
          aria-label={ariaLabel}
          onKeyDown={handleListKeyDown}
        >
          {!options.length && (
            <span className="custom-select-empty">暂无可选项</span>
          )}
          {options.map((option, index) => (
            <button
              ref={(node) => {
                optionRefs.current[index] = node;
              }}
              id={`${listId}-option-${index}`}
              type="button"
              role="option"
              aria-label={renderOption ? option.label : undefined}
              aria-selected={option.value === value}
              title={
                option.description
                  ? `${option.label} · ${option.description}`
                  : option.label
              }
              className={
                option.value === value || index === activeIndex
                  ? "selected"
                  : ""
              }
              disabled={option.disabled}
              tabIndex={-1}
              key={option.value}
              onClick={() => choose(index)}
              onPointerMove={(event) => {
                if (event.pointerType !== "touch" && !option.disabled)
                  setActiveIndex(index);
              }}
            >
              {renderOption ? (
                renderOption(option)
              ) : (
                <>
                  <span>
                    {option.icon}
                    {option.swatch ? (
                      <i
                        className="custom-select-swatch"
                        style={{ background: option.swatch }}
                        aria-hidden="true"
                      />
                    ) : null}
                    {option.label}
                  </span>
                  {option.description ? (
                    <small>{option.description}</small>
                  ) : null}
                </>
              )}
            </button>
          ))}
        </div>
      ) : null}
    </div>
  );
}
