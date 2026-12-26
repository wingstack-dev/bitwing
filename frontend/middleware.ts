import { NextResponse, type NextRequest } from "next/server.js";

function originMatchesHost(origin: string, host: string): boolean {
  if (!/^https?:\/\/[^/?#@\\\s]+$/i.test(origin)) return false;
  try {
    const url = new URL(origin);
    return url.host === new URL(`${url.protocol}//${host}`).host;
  } catch {
    return false;
  }
}

export function middleware(request: NextRequest) {
  // Node forwards dashboard requests with a loopback Host, so reject rebinding here.
  const host = request.headers.get("host") ?? "";
  if (!/^(localhost|127\.0\.0\.1|\[::1\])(?::[0-9]+)?$/i.test(host)) {
    return new NextResponse("Forbidden", { status: 403 });
  }
  const origin = request.headers.get("origin");
  if (
    request.method !== "GET" &&
    request.method !== "HEAD" &&
    origin !== null &&
    !originMatchesHost(origin, host)
  ) {
    return new NextResponse("Forbidden", { status: 403 });
  }
  const token = process.env.BITWING_API_TOKEN;
  const path = request.nextUrl.pathname;
  if (!token || (path !== "/api" && !path.startsWith("/api/"))) {
    return NextResponse.next();
  }
  const headers = new Headers(request.headers);
  headers.set("Authorization", `Bearer ${token}`);
  return NextResponse.next({ request: { headers } });
}

export const config = {
  matcher: "/:path*",
};
