import { Suspense, type ReactNode } from "react";
import { TicketWorkspace } from "./TicketWorkspace";
import { TicketDetail } from "./TicketDetail";

export function TicketWorkspacePage({
  title,
  selected,
  children,
}: {
  title: string;
  selected: string | null;
  children: ReactNode;
}) {
  return (
    <main className="ticket-workspace-page">
      <Suspense>
        <TicketWorkspace
          title={title}
          selectedTicket={selected}
          detail={
            selected ? (
              <Suspense
                key={selected}
                fallback={<p className="meta" role="status">Loading ticket…</p>}
              >
                <TicketDetail ticketKey={selected} />
              </Suspense>
            ) : null
          }
        >
          {children}
        </TicketWorkspace>
      </Suspense>
    </main>
  );
}
