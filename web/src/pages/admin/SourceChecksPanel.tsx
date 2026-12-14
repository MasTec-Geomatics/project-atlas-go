import { Alert, Anchor, Button, Group, Stack, Table, Text, Title } from "@mantine/core";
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

export function SourceChecksPanel() {
  const summary = useReferenceListSourceChecks();
  const load = useReferenceStartLoads();
  const query = useQueryClient();
  const [running, setRunning] = useState(false);
  const [message, setMessage] = useState("");
  const [error, setError] = useState(false);
  const active = useRef<AbortController | null>(null);
  const dates = useDateSettings();

  useEffect(() => () => active.current?.abort(), []);

  const data = summary.data?.status === 200 ? summary.data.data : undefined;
  const updates = data?.updates ?? [];
  const history = data?.mode_history ?? [];
  const eligible = updates.filter(
    (update) => update.error === null && Boolean(update.publication_id),
  );

  async function check() {
    const controller = new AbortController();
    active.current = controller;
    setError(false);
    setRunning(true);
    setMessage("Waiting for the source check worker.");
    try {
      await runSourceChecks(controller.signal, (event) => {
        if (event.stage === "checking") {
          setMessage(
            `Checked ${event.checked ?? 0} of ${event.total ?? 0} · ${event.layer} · ${event.state}`,
          );
        } else {
          setMessage(`Check finished for ${event.checked ?? 0} layer and state pairs.`);
        }
      });
      await query.invalidateQueries({ queryKey: getReferenceListSourceChecksQueryKey() });
    } catch (error) {
      if (!controller.signal.aborted) {
        setError(true);
        setMessage(error instanceof Error ? error.message : "The source check failed.");
      }
    } finally {
      if (!controller.signal.aborted) setRunning(false);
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
        <Button loading={running} onClick={() => void check()}>
          Check for updates
        </Button>
        {eligible.length > 0 && (
          <Button variant="light" loading={load.isPending} onClick={() => void refresh()}>
            Load available updates
          </Button>
        )}
      </Group>
      {message && <Alert color={error ? "red" : "blue"}>{message}</Alert>}
      {summary.isError && (
        <Alert color="red">Could not load source updates. {summary.error.message}</Alert>
      )}
      {data && (
        <Text size="sm">
          {data.checked_count} checked · {data.unchecked_count} unchecked
          {data.checked_at && ` · Last checked ${formatDate(data.checked_at, dates)}`}
        </Text>
      )}
      {updates.length > 0 && (
        <Table.ScrollContainer minWidth={550}>
          <Table striped>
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
                  <Table.Td>{update.error ?? "New version available"}</Table.Td>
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
