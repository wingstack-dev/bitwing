import { getQueue } from "@/lib/api";
import { QueueView } from "@/components/QueueView";
import { TicketWorkspacePage } from "@/components/TicketWorkspacePage";
import { pageParams } from "@/lib/pageParams";

export const dynamic = "force-dynamic";

export default async function QueuePage({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const params = pageParams(await searchParams);
  return (
    <TicketWorkspacePage title="Queue" selected={params.get("ticket")}>
      <QueueView tickets={await getQueue()} />
    </TicketWorkspacePage>
  );
}
