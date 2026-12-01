import { ADMIN_TOKEN_HEADER, reload } from "../../../lib/backend";

// POST /admin/reload forwards the X-Admin-Token header to Go, which decides:
// 404 when reload is disabled, 401 for a wrong token.
export async function POST(request: Request): Promise<Response> {
  const answer = await reload(request.headers.get(ADMIN_TOKEN_HEADER));
  return new Response(answer.body, {
    status: answer.status,
    headers: {
      "Content-Type": "application/json",
      "Cache-Control": "no-store",
    },
  });
}
