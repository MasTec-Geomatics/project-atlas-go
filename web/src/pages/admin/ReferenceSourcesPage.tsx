import { Alert, Anchor, Group, Loader, Stack, Table, Text, Title } from "@mantine/core";
import { Link } from "@tanstack/react-router";

import { useReferenceListSources } from "@/api/generated";
import { DateSettingsMenu } from "@/dates/DateSettingsMenu";

import classes from "./ReferenceSourcesPage.module.css";

export function ReferenceSourcesPage() {
  const sources = useReferenceListSources();
  const rows = sources.data?.status === 200 ? sources.data.data : [];
  return (
    <Stack gap={0}>
      <Stack className={classes.header}>
        <Group justify="space-between">
          <Anchor component={Link} to="/admin/reference" c="inherit">
            Reference Loaders
          </Anchor>
          <DateSettingsMenu />
        </Group>
        <Title className={classes.accent}>Reference Sources</Title>
      </Stack>
      <div className={classes.content}>
        {sources.isPending && <Loader aria-label="Loading sources" />}
        {sources.isError && <Alert color="red">{sources.error.message}</Alert>}
        {sources.isSuccess && rows.length === 0 && (
          <Text>No reference sources are configured.</Text>
        )}
        {rows.length > 0 && (
          <Table.ScrollContainer minWidth={790}>
            <Table className={classes.table} striped>
              <Table.Thead>
                <Table.Tr className={classes.headRow}>
                  <Table.Th className={classes.layerColumn}>Layer</Table.Th>
                  <Table.Th className={classes.stateColumn}>State</Table.Th>
                  <Table.Th className={classes.linkColumn}>Source</Table.Th>
                  <Table.Th className={classes.formatColumn}>Format</Table.Th>
                  <Table.Th className={classes.enabledColumn}>Enabled</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {rows.map((source) => (
                  <Table.Tr key={source.id}>
                    <Table.Td>{source.layer}</Table.Td>
                    <Table.Td>{source.state ?? "Federal"}</Table.Td>
                    <Table.Td className={classes.link} title={source.download_url}>
                      {source.download_url}
                    </Table.Td>
                    <Table.Td>{source.format}</Table.Td>
                    <Table.Td>{source.is_enabled ? "Yes" : "No"}</Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
          </Table.ScrollContainer>
        )}
      </div>
    </Stack>
  );
}
