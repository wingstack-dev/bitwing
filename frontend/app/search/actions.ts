"use server";

import { apiFetch } from "@/lib/api";

const BASE_URL =
  process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:3201";

export type SearchResults = {
  tickets: { id: string; title: string; status: string; priority: string }[];
};

export async function searchAction(q: string): Promise<SearchResults> {
  const empty: SearchResults = { tickets: [] };
  try {
    const res = await apiFetch(
      `${BASE_URL}/api/work/search?q=${encodeURIComponent(q)}`,
      { cache: "no-store" },
    );
    if (!res.ok) return empty;
    const data = await res.json();
    return { tickets: data.tickets ?? [] };
  } catch {
    return empty;
  }
}
