import { redirect } from "next/navigation";

export default async function TicketPage({
  params,
}: {
  params: Promise<{ key: string }>;
}) {
  const { key } = await params;
  redirect(`/tasks?ticket=${encodeURIComponent(key)}`);
}
