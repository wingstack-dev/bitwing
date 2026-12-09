export function pageParams(
  search: Record<string, string | string[] | undefined>,
): URLSearchParams {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(search)) {
    if (value !== undefined)
      params.set(key, Array.isArray(value) ? value[0] : value);
  }
  return params;
}
