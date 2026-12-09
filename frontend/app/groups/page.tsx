import { getGroups } from "@/lib/api";
import { GroupsView } from "@/components/GroupsView";
import { TicketWorkspacePage } from "@/components/TicketWorkspacePage";
import { groupListProjection } from "@/lib/groupList";
import { snoozeFilterValue } from "@/lib/snooze";
import { pageParams } from "@/lib/pageParams";

export const dynamic = "force-dynamic";

export default async function GroupsPage({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const params = pageParams(await searchParams);
  const groups = await getGroups(snoozeFilterValue(params.get("snooze"))).catch(
    () => null,
  );
  return (
    <TicketWorkspacePage title="Groups" selected={params.get("ticket")}>
      {groups ? (
        <GroupsView groups={groupListProjection(groups)} />
      ) : (
        <p role="alert" className="meta">
          Could not load groups. Refresh to try again.
        </p>
      )}
    </TicketWorkspacePage>
  );
}
