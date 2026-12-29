// Old stores may still contain the retired mode. Preserve arbitrary user state.
export function runtimeMode(value: string | null): string | null {
  return value === "eco" ? null : value;
}
