export type SnoozeRecord = {
  snoozed_until?: string;
  effective_snoozed_until?: string;
  snoozed_by_group?: string;
};
export const SNOOZE_FILTERS = ["active", "snoozed", "all"] as const;
export type SnoozeFilterValue = (typeof SNOOZE_FILTERS)[number];
export function snoozeFilterValue(
  raw: string | null | undefined,
): SnoozeFilterValue {
  return SNOOZE_FILTERS.find((value) => value === raw) ?? "active";
}
export function localSnoozeDate(iso: string): string {
  const date = new Date(iso);
  if (!Number.isFinite(date.getTime())) return "";
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
}
export function snoozeDateISO(value: string): string | null {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return null;
  const [year, month, day] = value.split("-").map(Number);
  const date = new Date(year, month - 1, day);
  if (
    date.getFullYear() !== year ||
    date.getMonth() !== month - 1 ||
    date.getDate() !== day
  )
    return null;
  return date.toISOString();
}
