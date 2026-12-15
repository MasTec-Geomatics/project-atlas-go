import { Alert, Anchor, Button, Group, Progress, Stack, Table, Text, Title } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";

import {
  getReferenceListSourceChecksQueryKey,
  useReferenceListSourceChecks,
  useReferenceStartLoads,
} from "@/api/generated";
import { runSourceChecks } from "@/api/sourceChecks";
import { useDateSettings } from "@/dates/dateSettings";
import { formatDate } from "@/dates/formatDate";

export function SourceChecksPanel({ selectedState }: { selectedState?: string | null }) {
  const summary = useReferenceListSourceChecks();
  const load = useReferenceStartLoads();
  const query = useQueryClient();
  const [running, setRunning] = useState(false);
  const [percent, setPercent] = useState(0);
  const [message, setMessage] = useState("");
  const [error, setError] = useState(false);
  const active = useRef<AbortController | null>(null);
  const dates = useDateSettings();

  useEffect(() => () => active.current?.abort(), []);

  const data = summary.data?.status === 200 ? summary.data.data : undefined;
  const visible = (entry: { state: string }) => !selectedState || entry.state === selectedState;
  const updates = (data?.updates ?? []).filter(visible);
  const history = (data?.mode_history ?? []).filter(visible);
  const eligible = updates.filter(
    (update) => update.error === null && Boolean(update.publication_id),
  );

  async function check() {
    const controller = new AbortController();
    active.current = controller;
    setError(false);
    setRunning(true);
    setPercent(0);
    setMessage("Waiting for the source check worker.");
    try {
      await runSourceChecks(controller.signal, (event) => {
        if (event.total && event.checked != null) {
          setPercent((event.checked / event.total) * 100);
        }
        if (event.stage === "checking") {
          setMessage(
            `Checked ${event.checked ?? 0} of ${event.total ?? 0} · ${event.layer} · ${event.state}`,
          );
        } else {
          setMessage(
            `Check finished for ${event.checked ?? 0} layer and state pairs across all states.`,
          );
        }
      });
    } catch (error) {
      if (!controller.signal.aborted) {
        setError(true);
        setMessage(error instanceof Error ? error.message : "The source check failed.");
      }
    } finally {
      if (!controller.signal.aborted) {
        // Completed observations can survive an interrupted progress stream.
        setRunning(false);
        void query.invalidateQueries({ queryKey: getReferenceListSourceChecksQueryKey() });
      }
    }
  }

  async function refresh() {
    setError(false);
    try {
      await load.mutateAsync({
        data: eligible.map(({ layer, state, federal_only, publication_id }) => ({
          layer,
          state,
          federal_only,
          expected_publication_id: publication_id,
        })),
      });
      setMessage("Updates queued in Reference Loaders.");
    } catch {
      setError(true);
      setMessage("The updated sources could not be queued. Check for updates again.");
      void query.invalidateQueries({ queryKey: getReferenceListSourceChecksQueryKey() });
    }
  }

  return (
    <Stack gap="sm">
      <Group>
        <Title order={2}>Source updates</Title>
        <Button loading={running} disabled={load.isPending} onClick={() => void check()}>
          Check for updates
        </Button>
        {eligible.length > 0 && (
          <Button
            variant="light"
            disabled={running || summary.isFetching || summary.isError}
            loading={load.isPending}
            onClick={() => void refresh()}
          >
            Load available updates
          </Button>
        )}
      </Group>
      {running && <Progress value={percent} animated aria-label="Check for updates progress" />}
      {message && <Alert color={error ? "red" : "blue"}>{message}</Alert>}
      {summary.isError && (
        <Alert color="red">Could not load source updates. {summary.error.message}</Alert>
      )}
      {data && (
        <Text size="sm">
          {selectedState && "All states · "}
          {data.checked_count} checked · {data.unchecked_count} unchecked
          {data.checked_at
            ? ` · Last checked ${formatDate(data.checked_at, dates)}`
            : " · Not checked for updates yet"}
        </Text>
      )}
      {data && data.checked_count > 0 && (
        <Text size="sm">
          Checks cover direct file downloads only. Services and managed shares in the same load are
          excluded.
        </Text>
      )}
      {data && data.checked_count > 0 && data.updates.length === 0 && (
        <Text size="sm">The latest source checks found no updates.</Text>
      )}
      {data && data.unchecked_count > 0 && (
        <Text size="sm">
          Unchecked loads need a new check or use a source without a file to check, such as a
          service or share.
        </Text>
      )}
      {updates.length > 0 && (
        <Table.ScrollContainer minWidth={550}>
          <Table striped aria-label="Updates">
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Layer</Table.Th>
                <Table.Th>State</Table.Th>
                <Table.Th>Last published</Table.Th>
                <Table.Th>Result</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {updates.map((update) => (
                <Table.Tr key={`${update.layer}/${update.state}`}>
                  <Table.Td>{update.layer}</Table.Td>
                  <Table.Td>{update.state}</Table.Td>
                  <Table.Td>
                    {update.last_pulled ? formatDate(update.last_pulled, dates) : "—"}
                  </Table.Td>
                  <Table.Td>
                    {update.error === null
                      ? "New version available"
                      : `Could not check · ${update.error}`}
                    {update.federal_only && (
                      <Text size="sm">
                        Loaded from federal sources only. Loading {update.state} separately uses its
                        state source when available.
                      </Text>
                    )}
                  </Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        </Table.ScrollContainer>
      )}
      {history.length > 0 && (
        <details>
          <summary>Latest verified checks by load mode ({history.length})</summary>
          <Text size="sm" c="dimmed">
            Historical checks may refer to earlier publications. Only current updates can be loaded.
          </Text>
          <Table.ScrollContainer minWidth={680}>
            <Table striped>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>Layer</Table.Th>
                  <Table.Th>State</Table.Th>
                  <Table.Th>Load mode</Table.Th>
                  <Table.Th>Version</Table.Th>
                  <Table.Th>Checked</Table.Th>
                  <Table.Th>Published</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {history.map((entry) => (
                  <Table.Tr key={`${entry.layer}/${entry.state}/${entry.federal_only}`}>
                    <Table.Td>{entry.layer}</Table.Td>
                    <Table.Td>{entry.state}</Table.Td>
                    <Table.Td>{entry.federal_only ? "Federal only" : "Standard"}</Table.Td>
                    <Table.Td>
                      {entry.version_state === "changed" ? "Changed" : "Unchanged"}
                    </Table.Td>
                    <Table.Td>{formatDate(entry.checked_at, dates)}</Table.Td>
                    <Table.Td>{formatDate(entry.last_pulled, dates)}</Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
          </Table.ScrollContainer>
        </details>
      )}
      {load.isSuccess && (
        <Anchor component={Link} to="/admin/reference">
          View queued loads
        </Anchor>
      )}
    </Stack>
  );
}
