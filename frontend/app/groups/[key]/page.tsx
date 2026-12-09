import Link from "next/link";
import { getGroup } from "@/lib/api";
import { GroupDetail } from "@/components/GroupDetail";

export const dynamic = "force-dynamic";

export default async function GroupPage({
  params,
}: {
  params: Promise<{ key: string }>;
}) {
  const { key } = await params;
  const group = await getGroup(key);

  if (!group) {
    return (
      <main>
        <h1>Not found</h1>
        <p className="meta">
          No group {key}. <Link href="/groups">Back to groups</Link>
        </p>
      </main>
    );
  }

  return (
    <main style={{ maxWidth: 1100 }}>
      <GroupDetail group={group} />
    </main>
  );
}
