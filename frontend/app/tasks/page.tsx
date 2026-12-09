import { getTicketPage, getGroups, flattenGroupMeta } from "@/lib/api";
import { TasksView } from "@/components/TasksView";
import { TicketWorkspacePage } from "@/components/TicketWorkspacePage";
import { pageParams } from "@/lib/pageParams";

export const dynamic = "force-dynamic";

export default async function TasksPage({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const params = pageParams(await searchParams);
  const [tickets, groups] = await Promise.all([
    getTicketPage(params),
    getGroups("all").catch(() => []),
  ]);
  return (
    <TicketWorkspacePage title="Tickets" selected={params.get("ticket")}>
      <TasksView listing={tickets} groupMeta={flattenGroupMeta(groups)} />
    </TicketWorkspacePage>
  );
}
