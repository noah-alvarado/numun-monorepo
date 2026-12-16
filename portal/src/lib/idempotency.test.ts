import { describe, expect, it } from "vitest";
import { create } from "@bufbuild/protobuf";
import {
  createContextValues,
  type Interceptor,
  type UnaryRequest,
  type UnaryResponse,
} from "@connectrpc/connect";

import {
  CheckInRequestSchema,
  DelegateService,
} from "@/gen/numun/v1/delegates_pb";
import {
  IDEMPOTENCY_HEADER,
  createIdempotencyInterceptor,
  uuidv7,
} from "@/lib/idempotency";

function checkIn(delegateId: string, methodName = "CheckIn") {
  const method = { ...DelegateService.method.checkIn, name: methodName };
  return {
    stream: false,
    service: DelegateService,
    method,
    requestMethod: "POST",
    url: `https://api.test/numun.v1.DelegateService/${methodName}`,
    init: {},
    signal: new AbortController().signal,
    header: new Headers(),
    contextValues: createContextValues(),
    message: create(CheckInRequestSchema, { delegateId }),
  } as unknown as UnaryRequest;
}

// Runs requests through the interceptor; each call settles when its
// returned resolver is called.
function harness(interceptor: Interceptor) {
  const sent: string[] = [];
  const call = (req: UnaryRequest) => {
    let settle!: () => void;
    const done = new Promise<void>((r) => (settle = r));
    const next = async () => {
      sent.push(req.header.get(IDEMPOTENCY_HEADER) ?? "");
      await done;
      return {} as UnaryResponse;
    };
    const result = interceptor(next as never)(req);
    return { settle, result };
  };
  return { sent, call };
}

function setup() {
  let n = 0;
  const interceptor = createIdempotencyInterceptor({
    isMutating: (m) => !/^(Get|List|Search)/.test(m),
    newKey: () => `key-${++n}`,
  });
  return harness(interceptor);
}

describe("idempotency interceptor", () => {
  it("keys mutating calls only", async () => {
    const h = setup();
    const a = h.call(checkIn("d1"));
    const b = h.call(checkIn("d1", "GetDelegate"));
    a.settle();
    b.settle();
    await Promise.all([a.result, b.result]);
    expect(h.sent).toEqual(["key-1", ""]);
  });

  it("reuses the key for a repeat sent while the first is in flight", async () => {
    const h = setup();
    const first = h.call(checkIn("d1"));
    const repeat = h.call(checkIn("d1"));
    const other = h.call(checkIn("d2"));
    for (const c of [first, repeat, other]) c.settle();
    await Promise.all([first.result, repeat.result, other.result]);
    expect(h.sent).toEqual(["key-1", "key-1", "key-2"]);
  });

  it("gives a repeat after the first settles a fresh key", async () => {
    const h = setup();
    const first = h.call(checkIn("d1"));
    first.settle();
    await first.result;

    const retry = h.call(checkIn("d1"));
    retry.settle();
    await retry.result;

    expect(h.sent).toEqual(["key-1", "key-2"]);
  });
});

describe("uuidv7", () => {
  it("encodes the timestamp, version and variant", () => {
    const id = uuidv7(0x0190_1234_5678);
    expect(id).toMatch(
      /^01901234-5678-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/,
    );
  });
});
