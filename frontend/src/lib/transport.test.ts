import { describe, expect, it, vi } from "vitest";

vi.mock("server-only", () => ({}));

const send = vi.fn();
vi.mock("@aws-sdk/client-lambda", () => ({
  InvokeCommand: class {
    constructor(
      readonly input: { FunctionName: string; Payload: Uint8Array },
    ) {}
  },
  LambdaClient: class {},
}));

import {
  FunctionError,
  functionURLResponse,
  lambdaTransport,
} from "./transport";

const encode = (v: unknown) => new TextEncoder().encode(JSON.stringify(v));
const invoke = lambdaTransport(
  "unframed-staging-backend",
  async () => ({ send }) as never,
);
const request = {
  method: "GET" as const,
  path: "/articles/a?x=1",
  headers: { "x-request-id": "id-1" },
};

describe("Lambda transport", () => {
  it("sends a Function URL event and maps the answer", async () => {
    send.mockResolvedValueOnce({
      Payload: encode({
        statusCode: 404,
        headers: { "Content-Type": "application/json", "X-Build-ID": "b1" },
        body: '{"error":"not found"}',
      }),
    });
    const signal = AbortSignal.timeout(1_000);
    expect(await invoke(request, signal)).toEqual({
      status: 404,
      headers: { "content-type": "application/json", "x-build-id": "b1" },
      body: '{"error":"not found"}',
    });
    const [command, options] = send.mock.lastCall!;
    expect(command.input.FunctionName).toBe("unframed-staging-backend");
    expect(JSON.parse(new TextDecoder().decode(command.input.Payload))).toEqual(
      {
        version: "2.0",
        rawPath: "/articles/a",
        rawQueryString: "x=1",
        headers: { "x-request-id": "id-1" },
        requestContext: { http: { method: "GET", path: "/articles/a" } },
        isBase64Encoded: false,
      },
    );
    expect(options.abortSignal).toBe(signal);
  });

  it("rejects a function error", async () => {
    send.mockResolvedValueOnce({
      FunctionError: "Unhandled",
      Payload: encode({}),
    });
    await expect(
      invoke(request, AbortSignal.timeout(1_000)),
    ).rejects.toBeInstanceOf(FunctionError);
  });

  it("rejects when the invoke times out", async () => {
    send.mockRejectedValueOnce(new DOMException("timed out", "TimeoutError"));
    await expect(invoke(request, AbortSignal.timeout(1))).rejects.toMatchObject(
      {
        name: "TimeoutError",
      },
    );
  });
});

describe("Function URL responses", () => {
  it("decodes a base64 body", () => {
    const body = Buffer.from('{"ok":true}').toString("base64");
    expect(
      functionURLResponse(
        JSON.stringify({ statusCode: 200, body, isBase64Encoded: true }),
      ),
    ).toEqual({ status: 200, headers: {}, body: '{"ok":true}' });
  });

  it.each([
    "{",
    "null",
    "[]",
    '{"body":"x"}',
    '{"statusCode":"200"}',
    '{"statusCode":200,"body":1}',
    '{"statusCode":200,"headers":"x"}',
  ])("rejects the malformed payload %s", (payload) => {
    expect(() => functionURLResponse(payload)).toThrow(FunctionError);
  });
});
