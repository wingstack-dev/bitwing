import Link from "next/link";
import {
  getBrief,
  getNeedsHumanInbox,
  getWorkSummary,
  getTicketPage,
  getGroups,
  type Brief,
  type Ticket,
} from "@/lib/api";
import { summarizeEntry } from "@/lib/brief";
import { TimeAgo } from "@/components/TimeAgo";
import { NeedsYou } from "@/components/NeedsYou";
import { SnoozeBadge, SnoozeIcon } from "@/components/Snooze";
import { flattenGroups } from "@/lib/groupList";
import { homeOpenCount } from "@/lib/workSummary";

export const dynamic = "force-dynamic";

function TriageTicket({ ticket }: { ticket: Ticket }) {
  return (
    <Link href={`/tasks/${ticket.id}`} className="triage-item">
      <span className="key">{ticket.id}</span>
      <span className={`pri ${ticket.priority}`}>{ticket.priority}</span>
      <span className={`badge ${ticket.status}`}>
        {ticket.status.replace("_", " ")}
      </span>
      <span className="title">{ticket.title}</span>
      <SnoozeBadge record={ticket} />
    </Link>
  );
}

// SEGMENT_SLICE caps entries per briefing window; the activity log holds the full stream.
const SEGMENT_SLICE = 5;

// A missing or empty briefing renders nothing -- the home page never breaks over it.
function BriefingCard({ brief }: { brief: Brief | null }) {
  if (!brief || brief.segments.length === 0) return null;
  return (
    <div className="card fade-up">
      <h2>Briefing</h2>
      {brief.segments.map((seg) => (
        <div key={seg.label} style={{ marginBottom: 10 }}>
          <p className="meta" style={{ margin: "0 0 4px" }}>
            {seg.label}
          </p>
          {seg.entries.slice(0, SEGMENT_SLICE).map((e, i) => (
            <div
              key={`${seg.label}-${e.at}-${i}`}
              style={{
                display: "flex",
                alignItems: "baseline",
                gap: 8,
                padding: "2px 0",
              }}
            >
              {e.ticket && (
                <Link href={`/tasks/${e.ticket}`} className="key">
                  {e.ticket}
                </Link>
              )}
              <span
                style={{
                  flex: 1,
                  overflow: "hidden",
                  textOverflow: "ellipsis",
                  whiteSpace: "nowrap",
                }}
              >
                {summarizeEntry(e)}
              </span>
              {e.actor && <span className="meta">{e.actor}</span>}
              <TimeAgo iso={e.at} />
            </div>
          ))}
          {seg.entries.length > SEGMENT_SLICE && (
            <p className="meta" style={{ margin: "2px 0 0" }}>
              <Link href="/activity">
                +{seg.entries.length - SEGMENT_SLICE} more in the activity log
              </Link>
            </p>
          )}
        </div>
      ))}
    </div>
  );
}

export default async function HomePage({
  searchParams,
}: {
  searchParams: Promise<{ all?: string }>;
}) {
  const { all } = await searchParams;
  const showAll = all === "1" || all === "true";
  const [
    summary,
    inbox,
    brief,
    ticketTriage,
    groups,
    snoozedTickets,
    snoozedRoots,
  ] = await Promise.all([
    getWorkSummary(),
    getNeedsHumanInbox(showAll),
    getBrief(60),
    getTicketPage(
      new URLSearchParams({ status: "triage", snooze: "active" }),
    ).catch(() => null),
    getGroups("active").catch(() => null),
    getTicketPage(new URLSearchParams({ snooze: "snoozed", limit: "8" })).catch(
      () => null,
    ),
    getGroups("snoozed").catch(() => null),
  ]);

  if (!summary) {
    return (
      <main>
        <h1>Home</h1>
        <p className="meta">
          Could not reach the bitwing API. Is the server running?
        </p>
      </main>
    );
  }

  const open = homeOpenCount(summary);
  const inProgress = summary.counts["in_flight"] ?? 0;
  const needsAttention = [...summary.urgent];
  const groupTriage = flattenGroups(groups ?? []).filter(
    (group) => group.status === "triage",
  );
  const snoozedGroups = flattenGroups(snoozedRoots ?? []).filter((group) =>
    Boolean(group.effective_snoozed_until),
  );
  return (
    <main>
      <div className="page-head fade-up">
        <h1>Home</h1>
        <p className="meta">Triage and recent throughput</p>
      </div>

      <div className="metric-row stagger">
        <Link
          href="/tasks?snooze=active"
          className="metric"
          title="All open tickets"
        >
          <div className="value">{open}</div>
          <div className="label">open tickets</div>
        </Link>
        <Link
          href="/tasks?status=in_flight&snooze=active"
          className="metric"
          title="Tickets being worked right now"
        >
          <div className="value">{inProgress}</div>
          <div className="label">in flight</div>
        </Link>
        <Link
          href="/tasks?status=done&closed=1&snooze=all"
          className="metric"
          title="Tickets finished in the last 7 days"
        >
          <div className="value">{summary.done_last_7d}</div>
          <div className="label">done in the last 7 days</div>
        </Link>
        <Link
          href="/tasks?closed=1&snooze=all"
          className="metric"
          title="Tickets created in the last 7 days"
        >
          <div className="value">{summary.created_last_7d}</div>
          <div className="label">created in the last 7 days</div>
        </Link>
      </div>

      {inbox && (
        <div className="fade-up" id="needs-you">
          <NeedsYou inbox={inbox} showAckAll={showAll} />
        </div>
      )}

      <div className="grid grid-2 home-triage-grid">
        <section
          className="card home-triage"
          aria-labelledby="ticket-triage-heading"
        >
          <div className="home-triage-head">
            <h2 id="ticket-triage-heading">
              Ticket triage{" "}
              <span className="home-triage-count">
                {ticketTriage?.matched ?? "–"}
              </span>
            </h2>
            <Link className="meta" href="/tasks?status=triage&snooze=active">
              View all →
            </Link>
          </div>
          <p className="meta">Tickets ready for a decision.</p>
          {ticketTriage ? (
            ticketTriage.tickets.length ? (
              ticketTriage.tickets
                .slice(0, 8)
                .map((ticket) => (
                  <TriageTicket key={ticket.id} ticket={ticket} />
                ))
            ) : (
              <div className="empty">No tickets waiting in triage.</div>
            )
          ) : (
            <p className="meta">
              Could not load ticket triage. Open the task list to try again.
            </p>
          )}
          <details className="home-snoozed" id="snoozed-tickets">
            <summary>
              <SnoozeIcon />
              <span>Snoozed tickets</span>
              <span className="home-triage-count">
                {snoozedTickets?.matched ?? "–"}
              </span>
            </summary>
            <div className="home-snoozed-items">
              {!snoozedTickets ? (
                <p className="meta">
                  Could not load snoozed tickets. Refresh to try again.
                </p>
              ) : snoozedTickets.tickets.length ? (
                <>
                  {snoozedTickets.tickets.slice(0, 8).map((ticket) => (
                    <TriageTicket key={ticket.id} ticket={ticket} />
                  ))}
                  {snoozedTickets.matched > 8 && (
                    <Link
                      className="meta home-snoozed-more"
                      href="/tasks?snooze=snoozed"
                    >
                      View all {snoozedTickets.matched} tickets →
                    </Link>
                  )}
                </>
              ) : (
                <p className="meta">No snoozed tickets.</p>
              )}
            </div>
          </details>
        </section>
        <section
          className="card home-triage"
          aria-labelledby="group-triage-heading"
        >
          <div className="home-triage-head">
            <h2 id="group-triage-heading">
              Group triage{" "}
              <span className="home-triage-count">
                {groups ? groupTriage.length : "–"}
              </span>
            </h2>
            <Link className="meta" href="/groups?show=triage&snooze=active">
              View all →
            </Link>
          </div>
          <p className="meta">Groups to organize or pick up next.</p>
          {!groups ? (
            <p className="meta">
              Could not load group triage. Open the groups list to try again.
            </p>
          ) : groupTriage.length ? (
            groupTriage.slice(0, 8).map((group) => (
              <Link
                className="triage-item"
                href={`/groups/${group.id}`}
                key={group.id}
              >
                <span className="key mono">{group.id}</span>
                <span className="title">{group.title}</span>
                {group.repo && <span className="meta">{group.repo}</span>}
              </Link>
            ))
          ) : (
            <div className="empty">No groups waiting in triage.</div>
          )}
          <details className="home-snoozed" id="snoozed-groups">
            <summary>
              <SnoozeIcon />
              <span>Snoozed groups</span>
              <span className="home-triage-count">
                {snoozedRoots ? snoozedGroups.length : "–"}
              </span>
            </summary>
            <div className="home-snoozed-items">
              {!snoozedRoots ? (
                <p className="meta">
                  Could not load snoozed groups. Refresh to try again.
                </p>
              ) : snoozedGroups.length ? (
                <>
                  {snoozedGroups.slice(0, 8).map((group) => (
                    <Link
                      className="triage-item"
                      href={`/groups/${group.id}`}
                      key={group.id}
                    >
                      <span className="key mono">{group.id}</span>
                      <span className="title">{group.title}</span>
                      <SnoozeBadge record={group} />
                    </Link>
                  ))}
                  {snoozedGroups.length > 8 && (
                    <Link
                      className="meta home-snoozed-more"
                      href="/groups?show=all&snooze=snoozed"
                    >
                      View all {snoozedGroups.length} groups →
                    </Link>
                  )}
                </>
              ) : (
                <p className="meta">No snoozed groups.</p>
              )}
            </div>
          </details>
        </section>
      </div>

      <BriefingCard brief={brief} />

      <div className="grid grid-2">
        <div className="col stagger">
          <div className="card">
            <h2>Needs attention</h2>
            {needsAttention.length === 0 ? (
              <div className="empty">Nothing urgent. Nice.</div>
            ) : (
              <>
                {needsAttention.map((t) => (
                  <TriageTicket key={t.id} ticket={t} />
                ))}
              </>
            )}
          </div>
        </div>

        <div className="col stagger">
          <div className="card">
            <h2>Recently completed</h2>
            {summary.recent_done.length === 0 ? (
              <div className="empty">Nothing finished in the last 7 days.</div>
            ) : (
              summary.recent_done.map((t) => (
                <Link
                  key={t.id}
                  href={`/tasks/${t.id}`}
                  className="triage-item"
                >
                  <span className="key">{t.id}</span>
                  <span className="title">{t.title}</span>
                  <TimeAgo iso={t.updated_at} />
                </Link>
              ))
            )}
          </div>
        </div>
      </div>
    </main>
  );
}
