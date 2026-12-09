import { ActivityView } from "@/components/ActivityView";
import { apiFetch, type ActivityEntry } from "@/lib/api";

export const dynamic = "force-dynamic";

const BASE_URL =
  process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:3201";

async function getActivity(): Promise<ActivityEntry[]> {
  // Filtering is client-side, so a facet never needs a round trip.
  const res = await apiFetch(`${BASE_URL}/api/work/activity?limit=200`, {
    cache: "no-store",
  });
  if (!res.ok) return [];
  return (await res.json()) ?? [];
}

export default async function ActivityPage() {
  const entries = await getActivity();

  return (
    <main style={{ maxWidth: 920 }}>
      <div className="page-head fade-up">
        <h1>Activity</h1>
        <p className="meta">
          The single activity-log spine: ticket lifecycle milestones derived
          from the event stream, interleaved with one-off logged actions that
          leave an artifact without opening a ticket. Newest first.
        </p>
      </div>
      <ActivityView entries={entries} />
    </main>
  );
}
