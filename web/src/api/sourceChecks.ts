import { z } from "zod";

import {
  referenceCheckSource,
  referenceRunSourceChecks,
  CheckEventStage,
  type CheckEvent,
  type CheckRequest,
  type SourcesCheckEvent,
} from "@/api/generated";

const linkEvent = z.object({
  stage: z.enum(CheckEventStage),
  progress_done: z.number().nonnegative().nullish(),
  progress_total: z.number().nonnegative().nullish(),
  error: z.string().nullish(),
  result: z
    .object({
      format: z.string().min(1),
      layers: z
        .array(z.object({ name: z.string().min(1), fields: z.array(z.string()) }))
        .min(1)
        .refine((layers) => new Set(layers.map((layer) => layer.name)).size === layers.length),
    })
    .nullish(),
});

export async function checkSource(
  request: CheckRequest,
  signal: AbortSignal,
  progress: (event: CheckEvent) => void,
): Promise<void> {
  const response = await referenceCheckSource(request, { signal });
  await readChecks(
    response.status === 200 ? response.stream : undefined,
    signal,
    2 * 1024 * 1024,
    (data) => {
      const parsed = linkEvent.safeParse(data);
      if (!parsed.success) throw invalidEvent();
      const { result, ...event } = parsed.data;
      if (event.stage === "failed")
        throw new Error(event.error || "The link could not be checked.");
      if (event.stage === "done" && !result) throw invalidEvent();
      progress({ ...event, result: result ?? undefined });
      return event.stage === "done";
    },
  );
}

export async function runSourceChecks(
  signal: AbortSignal,
  progress: (event: SourcesCheckEvent) => void,
): Promise<void> {
  const response = await referenceRunSourceChecks({ signal });
  await readChecks(response.status === 200 ? response.stream : undefined, signal, 65536, (data) => {
    const event = data as SourcesCheckEvent;
    if (event?.stage === "failed") throw new Error(event.error ?? "The source check failed.");
    if (event?.stage !== "checking" && event?.stage !== "done") throw invalidEvent();
    progress(event);
    return event.stage === "done";
  });
}

function invalidEvent() {
  return new Error("The source check returned an invalid event.");
}

async function readChecks(
  stream: Response | undefined,
  signal: AbortSignal,
  limit: number,
  process: (event: unknown) => boolean,
) {
  if (!stream?.body) throw new Error("The source check did not return a progress stream.");
  const reader = stream.body.pipeThrough(new TextDecoderStream()).getReader();
  const cancel = () => reader.cancel().catch(() => undefined);
  signal.addEventListener("abort", cancel, { once: true });
  let rest = "";
  try {
    while (!signal.aborted) {
      const result = await reader.read();
      if (signal.aborted) return;
      const lines = (rest + (result.value ?? "")).split("\n");
      rest = result.done ? "" : (lines.pop() ?? "");
      if (rest.length > limit) throw invalidEvent();
      for (const line of lines) {
        if (line.length > limit) throw invalidEvent();
        if (!line.trim()) continue;
        let data: unknown;
        try {
          data = JSON.parse(line);
        } catch {
          throw invalidEvent();
        }
        if (process(data)) return;
      }
      if (result.done) break;
    }
    if (!signal.aborted) throw new Error("The source check stream ended before completion.");
  } finally {
    signal.removeEventListener("abort", cancel);
    await cancel();
    reader.releaseLock();
  }
}
