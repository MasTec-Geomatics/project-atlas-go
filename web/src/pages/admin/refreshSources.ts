import type { QueryClient } from "@tanstack/react-query";
import {
  getReferenceListLayersQueryKey,
  getReferenceListSourceChecksQueryKey,
  getReferenceListSourcesQueryKey,
} from "@/api/generated";

export function refreshSources(query: QueryClient) {
  return Promise.all([
    query.invalidateQueries({ queryKey: getReferenceListSourcesQueryKey() }),
    query.invalidateQueries({ queryKey: getReferenceListLayersQueryKey() }),
    query.invalidateQueries({ queryKey: getReferenceListSourceChecksQueryKey() }),
  ]);
}
