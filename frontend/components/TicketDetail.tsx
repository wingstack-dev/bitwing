import {
  getGroups,
  getOwnerActor,
  getTicket,
  getTicketDeliveryContract,
  getTicketReport,
  getTicketTimeline,
  type GroupNode,
} from "@/lib/api";
import { TicketEditor, type GroupOption } from "@/components/TicketEditor";

function flattenGroups(nodes: GroupNode[], depth = 0): GroupOption[] {
  return nodes.flatMap((n) => [
    { key: n.id, title: n.title, depth },
    ...flattenGroups(n.groups ?? [], depth + 1),
  ]);
}

export async function TicketDetail({ ticketKey: key }: { ticketKey: string }) {
  const [ticket, groups, timeline, deliveryContract, report, ownerActor] =
    await Promise.all([
      getTicket(key),
      getGroups("all").catch(() => []),
      getTicketTimeline(key),
      getTicketDeliveryContract(key),
      getTicketReport(key),
      getOwnerActor(),
    ]);

  if (!ticket) {
    return (
      <div role="alert">
        <h1>Not found</h1>
        <p className="meta">
          Could not load ticket {key}. It may have been removed; refresh to try
          again.
        </p>
      </div>
    );
  }

  return (
    <div>
      <TicketEditor
        key={key}
        embedded
        ticket={ticket}
        ownerActor={ownerActor}
        timeline={timeline}
        groupOptions={flattenGroups(groups)}
        deliveryContract={deliveryContract}
        report={report}
      />
    </div>
  );
}
