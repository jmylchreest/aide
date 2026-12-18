import { useState, type ReactNode } from "react";

interface Props<T> {
  items: T[];
  id: (item: T) => string;
  label: (item: T) => ReactNode;
  detail: (item: T) => ReactNode;
  name: string;
  preferredId?: string;
}
export function Inspector<T>({
  items,
  id,
  label,
  detail,
  name,
  preferredId,
}: Props<T>) {
  const [key, select] = useState("");
  const current = items.find((x) => id(x) === (key || preferredId)) ?? items[0];
  if (!current) return null;
  return (
    <div className="record-inspector">
      <div role="group" aria-label={name}>
        {items.map((x) => (
          <button
            type="button"
            key={id(x)}
            aria-pressed={x === current}
            onClick={() => select(id(x))}
          >
            {label(x)}
          </button>
        ))}
      </div>
      <article key={id(current)} aria-label={name + " detail"}>
        {detail(current)}
      </article>
    </div>
  );
}
