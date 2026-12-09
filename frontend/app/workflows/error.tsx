"use client";
export default function WorkflowError({ reset }: { reset: () => void }) {
  return (
    <main className="workflow-page">
      <div className="panel">
        <h1>Could not load workflows</h1>
        <p className="meta">
          Bitwing did not return this page. Try loading it again.
        </p>
        <button onClick={reset}>Try again</button>
      </div>
    </main>
  );
}
