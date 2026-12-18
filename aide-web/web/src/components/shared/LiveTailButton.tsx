import { Radio } from "lucide-react";
import type { EventStreamStatus } from "@/hooks/useEventStream";

interface LiveTailButtonProps {
  active: boolean;
  disabled?: boolean;
  onToggle: () => void;
  status?: EventStreamStatus;
}

export function LiveTailButton({
  active,
  onToggle,
  status,
  disabled,
}: LiveTailButtonProps) {
  return (
    <button
      type="button"
      onClick={onToggle}
      className="control"
      aria-pressed={active}
      disabled={disabled}
      title={active && status ? `stream: ${status}` : undefined}
    >
      <Radio className={"w-3.5 h-3.5 " + (active ? "animate-pulse" : "")} />
      {!active
        ? "Tail"
        : status === "error" || status === "closed"
          ? "Offline"
          : status === "connecting"
            ? "Connecting…"
            : "Live"}
    </button>
  );
}
