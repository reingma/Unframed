import "server-only";

import type { LambdaClient } from "@aws-sdk/client-lambda";

// A BackendRequest is one call to a Go route. Header names are lowercase.
export type BackendRequest = {
  method: "GET" | "POST";
  path: string;
  headers: Record<string, string>;
};

// A BackendResponse is Go's answer. Header names are lowercase.
export type BackendResponse = {
  status: number;
  headers: Record<string, string>;
  body: string;
};

// A Transport delivers a request to Go. It rejects when Go cannot answer:
// a network failure, a timeout through signal, or a Lambda function error.
export type Transport = (
  request: BackendRequest,
  signal: AbortSignal,
) => Promise<BackendResponse>;

// httpTransport calls a Go server over HTTP, as in local development.
export function httpTransport(baseUrl: string): Transport {
  return async (request, signal) => {
    const response = await fetch(new URL(request.path, baseUrl), {
      method: request.method,
      cache: "no-store",
      headers: request.headers,
      signal,
    });
    const headers: Record<string, string> = {};
    response.headers.forEach((value, name) => (headers[name] = value));
    return { status: response.status, headers, body: await response.text() };
  };
}

type FunctionURLResponse = {
  statusCode?: unknown;
  headers?: unknown;
  body?: unknown;
  isBase64Encoded?: unknown;
};

export class FunctionError extends Error {
  constructor(readonly kind: string) {
    super(`backend function error: ${kind}`);
    this.name = "FunctionError";
  }
}

// lambdaTransport invokes the Go Lambda with a Function URL event, the shape
// its router serves (ADR 0010).
export function lambdaTransport(
  functionName: string,
  client: () => Promise<LambdaClient>,
): Transport {
  return async (request, signal) => {
    const { InvokeCommand } = await import("@aws-sdk/client-lambda");
    const url = new URL(request.path, "http://go");
    const event = {
      version: "2.0",
      rawPath: url.pathname,
      rawQueryString: url.search.slice(1),
      headers: request.headers,
      requestContext: { http: { method: request.method, path: url.pathname } },
      isBase64Encoded: false,
    };
    const result = await (
      await client()
    ).send(
      new InvokeCommand({
        FunctionName: functionName,
        Payload: new TextEncoder().encode(JSON.stringify(event)),
      }),
      { abortSignal: signal },
    );
    if (result.FunctionError) throw new FunctionError(result.FunctionError);
    return functionURLResponse(new TextDecoder().decode(result.Payload));
  };
}

// functionURLResponse parses the Function URL response Go returns. A payload
// that is not one is a function error.
export function functionURLResponse(payload: string): BackendResponse {
  let parsed: FunctionURLResponse;
  try {
    parsed = JSON.parse(payload) as FunctionURLResponse;
  } catch {
    throw new FunctionError("MalformedResponse");
  }
  const { statusCode, headers, body, isBase64Encoded } = parsed ?? {};
  if (
    typeof statusCode !== "number" ||
    (body !== undefined && typeof body !== "string") ||
    (headers !== undefined && (typeof headers !== "object" || !headers))
  ) {
    throw new FunctionError("MalformedResponse");
  }
  const lowercase: Record<string, string> = {};
  for (const [name, value] of Object.entries(headers ?? {})) {
    if (typeof value === "string") lowercase[name.toLowerCase()] = value;
  }
  const text = body ?? "";
  return {
    status: statusCode,
    headers: lowercase,
    body: isBase64Encoded ? Buffer.from(text, "base64").toString("utf8") : text,
  };
}

let lambdaClient: Promise<LambdaClient> | undefined;

function sharedLambdaClient(): Promise<LambdaClient> {
  lambdaClient ??= import("@aws-sdk/client-lambda").then(
    ({ LambdaClient }) => new LambdaClient({}),
  );
  return lambdaClient;
}

// transport selects Lambda Invoke when BACKEND_FUNCTION_NAME is set, as on
// AWS, and otherwise HTTP to BACKEND_URL.
export function transport(): Transport {
  const functionName = process.env.BACKEND_FUNCTION_NAME;
  if (functionName) return lambdaTransport(functionName, sharedLambdaClient);
  return httpTransport(process.env.BACKEND_URL || "http://127.0.0.1:8080");
}
