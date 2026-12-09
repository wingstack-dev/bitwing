export default function LoadingTasks() {
  return (
    <main>
      <h1>Tickets</h1>
      <div className="card meta" role="status" aria-busy="true">
        Loading tickets…
      </div>
    </main>
  );
}
