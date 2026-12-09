import { CheckHealth } from "@/components/CheckHealth";
import { FINDING_PAGE_SIZE } from "@/lib/findings";
import { FindingsView } from "@/components/FindingsView";
import {
  getCheckSources,
  getFindingFacets,
  getFindings,
  type FindingFilter,
} from "@/lib/api";

export const dynamic = "force-dynamic";


type FindingSearchParams = Partial<
  Record<"source" | "kind" | "label" | "repo" | "severity" | "status" | "ticket" | "q", string>
>;

function filtersFromSearch(params: FindingSearchParams): FindingFilter {
  return {
    source: params.source,
    kind: params.kind,
    label: params.label,
    repo: params.repo,
    severity: params.severity,
    status: params.status,
    ticket: params.ticket,
    q: params.q,
  };
}

export default async function FindingsPage({
  searchParams,
}: {
  searchParams: Promise<FindingSearchParams>;
}) {
  const filters = filtersFromSearch(await searchParams);
  const [batch, facets, sources] = await Promise.all([
    getFindings({ ...filters, limit: FINDING_PAGE_SIZE + 1 }),
    getFindingFacets(),
    getCheckSources(),
  ]);
  const findings = batch.slice(0, FINDING_PAGE_SIZE);

  return (
    <main style={{ maxWidth: 920 }}>
      <div className="page-head fade-up">
        <h1>Findings</h1>
        <p className="meta">
          Audit results and manual observations, including friction. Stable
          fingerprints refresh repeated findings instead of duplicating them;
          sustained findings can be promoted to tickets.
        </p>
      </div>
      <CheckHealth sources={sources} />
      <FindingsView
        findings={findings}
        facetCounts={facets}
        hasMore={batch.length > FINDING_PAGE_SIZE}
      />
    </main>
  );
}
