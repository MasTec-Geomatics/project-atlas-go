import {
  Alert,
  Anchor,
  Button,
  Group,
  Loader,
  Select,
  Stack,
  Table,
  Text,
  Title,
  UnstyledButton,
} from "@mantine/core";
import { IconArrowDown, IconArrowUp, IconSelector } from "@tabler/icons-react";
import {
  createSortedRowModel,
  rowSortingFeature,
  sortFn_text,
  tableFeatures,
  useTable,
} from "@tanstack/react-table";
import { Link } from "@tanstack/react-router";
import { useMemo, useState } from "react";

import { useReferenceListSources, useReferenceListStates, type SourceRead } from "@/api/generated";
import { DateSettingsMenu } from "@/dates/DateSettingsMenu";

import classes from "./ReferenceSourcesPage.module.css";
import { SourceEditor } from "./SourceEditor";
import { SourceTransfer } from "./SourceTransfer";
import { SourceChecksPanel } from "./SourceChecksPanel";

const features = tableFeatures({ rowSortingFeature, sortedRowModel: createSortedRowModel() });
const columns = [
  {
    id: "layer",
    label: "Layer",
    width: classes.layerColumn,
    accessorFn: (source: SourceRead) => source.layer,
  },
  {
    id: "state",
    label: "State",
    width: classes.stateColumn,
    accessorFn: (source: SourceRead) => source.state ?? "Federal",
  },
  {
    id: "download_url",
    label: "Source",
    width: classes.linkColumn,
    accessorFn: (source: SourceRead) => source.download_url,
  },
  {
    id: "format",
    label: "Format",
    width: classes.formatColumn,
    accessorFn: (source: SourceRead) => source.format,
  },
  {
    id: "is_enabled",
    label: "Enabled",
    width: classes.flagColumn,
    accessorFn: (source: SourceRead) => (source.is_enabled ? "Yes" : "No"),
  },
  {
    id: "is_heavy",
    label: "Heavy",
    width: classes.flagColumn,
    accessorFn: (source: SourceRead) => (source.is_heavy ? "Yes" : "No"),
  },
];

export function ReferenceSourcesPage() {
  const sources = useReferenceListSources();
  const states = useReferenceListStates();
  const [selectedState, setSelectedState] = useState<string | null>(null);
  const [editor, setEditor] = useState<SourceRead | null>();
  const rows = useMemo(() => {
    const all = sources.data?.status === 200 ? sources.data.data : [];
    return selectedState === null
      ? all
      : all.filter((source) => source.state === null || source.state === selectedState);
  }, [sources.data, selectedState]);
  const table = useTable({
    features,
    columns,
    data: rows,
    defaultColumn: { sortFn: sortFn_text },
    sortDescFirst: false,
    enableMultiSort: false,
    enableSortingRemoval: false,
  });
  const options =
    states.data?.status === 200
      ? states.data.data.map((state) => ({
          value: state.code,
          label: `${state.name} (${state.code})`,
        }))
      : [];
  return (
    <Stack gap={0}>
      <Stack className={classes.header}>
        <Group justify="space-between">
          <Anchor component={Link} to="/admin/reference" c="inherit">
            Reference Loaders
          </Anchor>
          <DateSettingsMenu />
        </Group>
        <Group justify="space-between">
          <Title className={classes.accent}>Reference Sources</Title>
          <Group>
            <SourceTransfer rows={rows} />
            <Button onClick={() => setEditor(null)}>Add source</Button>
          </Group>
        </Group>
      </Stack>
      <div className={classes.content}>
        <Select
          label="Filter by state"
          placeholder="All states and federal sources"
          description="Federal sources stay visible for every state."
          searchable
          clearable
          clearButtonProps={{
            "aria-label": "Clear state filter",
            "aria-hidden": false,
            tabIndex: 0,
          }}
          maw={340}
          data={options}
          value={selectedState}
          onChange={setSelectedState}
          disabled={states.isPending}
          error={states.isError ? "Could not load states." : undefined}
        />
        <SourceChecksPanel selectedState={selectedState} />
        {sources.isPending && <Loader aria-label="Loading sources" />}
        {sources.isError && <Alert color="red">{sources.error.message}</Alert>}
        {sources.isSuccess && rows.length === 0 && (
          <Text>
            {sources.data?.status === 200 && sources.data.data.length
              ? "No sources match this state."
              : "No reference sources are configured."}
          </Text>
        )}
        {rows.length > 0 && (
          <Table.ScrollContainer minWidth={790}>
            <Table className={classes.table} striped>
              <Table.Thead>
                <Table.Tr className={classes.headRow}>
                  {columns.map(({ id, label, width }) => {
                    const column = table.getColumn(id);
                    const order = column?.getIsSorted();
                    const Icon =
                      order === "asc"
                        ? IconArrowUp
                        : order === "desc"
                          ? IconArrowDown
                          : IconSelector;
                    return (
                      <Table.Th
                        key={id}
                        className={width}
                        aria-sort={
                          order === "asc"
                            ? "ascending"
                            : order === "desc"
                              ? "descending"
                              : undefined
                        }
                      >
                        <UnstyledButton
                          className={classes.sort}
                          onClick={column?.getToggleSortingHandler()}
                        >
                          {label}
                          <Icon size={14} aria-hidden="true" />
                        </UnstyledButton>
                      </Table.Th>
                    );
                  })}
                  <Table.Th className={classes.editColumn}>Actions</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {table.getRowModel().rows.map(({ original: source }) => (
                  <Table.Tr key={source.id}>
                    {columns.map(({ id, accessorFn }) => (
                      <Table.Td
                        key={id}
                        className={id === "download_url" ? classes.link : undefined}
                        title={id === "download_url" ? source.download_url : undefined}
                      >
                        {accessorFn(source)}
                      </Table.Td>
                    ))}
                    <Table.Td>
                      <Button size="compact-sm" variant="subtle" onClick={() => setEditor(source)}>
                        Edit
                      </Button>
                    </Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
          </Table.ScrollContainer>
        )}
      </div>
      {editor !== undefined && <SourceEditor source={editor} close={() => setEditor(undefined)} />}
    </Stack>
  );
}
