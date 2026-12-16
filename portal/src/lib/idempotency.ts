// Idempotency-Key on mutating RPCs (API.md §8). The API holds a 60s lock per
// key, so a repeat of the same call sent while the first is still in flight
// (a double-click on a button that doesn't disable itself) reuses the first
// call's key and is turned away instead of applied twice. Once a call
// settles, the next identical one gets a fresh key: retrying after a result
// is deliberate.

import { toJsonString } from "@bufbuild/protobuf";
import type { Interceptor } from "@connectrpc/connect";

export const IDEMPOTENCY_HEADER = "Idempotency-Key";

export function createIdempotencyInterceptor(opts: {
  isMutating: (methodName: string) => boolean;
  newKey?: () => string;
}): Interceptor {
  const newKey = opts.newKey ?? (() => uuidv7());
  const inFlight = new Map<string, { key: string; count: number }>();

  return (next) => async (req) => {
    if (req.stream || !opts.isMutating(req.method.name)) {
      return next(req);
    }
    const fingerprint = `${req.url}\n${toJsonString(req.method.input, req.message)}`;
    let entry = inFlight.get(fingerprint);
    if (!entry) {
      entry = { key: newKey(), count: 0 };
      inFlight.set(fingerprint, entry);
    }
    entry.count++;
    req.header.set(IDEMPOTENCY_HEADER, entry.key);
    try {
      return await next(req);
    } finally {
      if (--entry.count === 0) inFlight.delete(fingerprint);
    }
  };
}

// uuidv7 returns an RFC 9562 version-7 UUID: a 48-bit millisecond timestamp
// followed by random bits.
export function uuidv7(ms: number = Date.now()): string {
  const b = new Uint8Array(16);
  crypto.getRandomValues(b);
  for (let i = 0; i < 6; i++) {
    b[i] = Math.floor(ms / 2 ** (8 * (5 - i))) & 0xff;
  }
  b[6] = (b[6] & 0x0f) | 0x70;
  b[8] = (b[8] & 0x3f) | 0x80;
  const hex = Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}
