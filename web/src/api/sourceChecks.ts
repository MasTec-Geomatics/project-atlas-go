import { referenceRunSourceChecks, type SourcesCheckEvent } from "@/api/generated";

export async function runSourceChecks(
  signal: AbortSignal,
  progress: (event: SourcesCheckEvent) => void,
): Promise<void> {
  const response = await referenceRunSourceChecks({ signal });
  if (response.status !== 200 || !response.stream?.body) {
    throw new Error("The source check did not return a progress stream.");
  }
  const reader = response.stream.body.pipeThrough(new TextDecoderStream()).getReader();
  let rest = "";
  try {
    while (!signal.aborted) {
      const result = await reader.read();
      if (result.done) break;
      const lines = (rest + result.value).split("\n");
      rest = lines.pop() ?? "";
      if (rest.length > 65536) throw new Error("The source check returned an invalid event.");
      for (const line of lines) {
        if (!line.trim()) continue;
        const event = JSON.parse(line) as SourcesCheckEvent;
        if (event.stage === "failed") throw new Error(event.error ?? "The source check failed.");
        if (event.stage === "done") {
          progress(event);
          return;
        }
        if (event.stage !== "checking")
          throw new Error("The source check returned an invalid event.");
        progress(event);
      }
    }
    if (!signal.aborted) throw new Error("The source check stream ended before completion.");
  } finally {
    await reader.cancel().catch(() => undefined);
    reader.releaseLock();
  }
}
