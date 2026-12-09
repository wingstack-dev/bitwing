// Independent of the Bitwing API: probing an application page would render
// server components, turning API or database load into a false startup failure.
export const dynamic = "force-static";

export function GET() {
  return new Response("ok\n", {
    status: 200,
    headers: { "content-type": "text/plain; charset=utf-8" },
  });
}
