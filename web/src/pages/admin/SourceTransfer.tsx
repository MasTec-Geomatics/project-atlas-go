import {
  Alert,
  Anchor,
  Button,
  Checkbox,
  Drawer,
  Group,
  Stack,
  Table,
  Text,
  Textarea,
} from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { z } from "zod";

import { ApiError } from "@/api/fetcher";
import { useReferenceImportSources, type SourceCreate, type SourceRead } from "@/api/generated";
import { refreshSources } from "./refreshSources";

const maxBytes = 4 * 1024 * 1024;
const text = z.string().nullish();
// Only transfer editable fields. The API validates provider and dataset policies.
const definition = z.object({
  layer: z.string(),
  state: text,
  download_url: z.string(),
  access_type: z.string(),
  format: z.string(),
  source_layer: text,
  file_name: text,
  license: text,
  attribution: text,
  keep: z.record(z.string(), z.array(z.string())).nullish(),
  clip_to_state: z.boolean().optional(),
  is_enabled: z.boolean().optional(),
  is_heavy: z.boolean().optional(),
});
const catalog = z.array(definition.strict()).min(1).max(500);
const template: SourceCreate[] = [
  {
    layer: "hydro.wetlands",
    state: "AR",
    download_url: "https://provider.example.org/wetlands.gpkg",
    access_type: "file",
    format: "GPKG",
    source_layer: null,
    file_name: null,
    license: null,
    attribution: null,
    keep: null,
    clip_to_state: true,
    is_enabled: false,
    is_heavy: true,
  },
];

function download(name: string, entries: SourceCreate[]) {
  const blob = new Blob([JSON.stringify(entries, null, 2)], { type: "application/json" });
  const link = document.createElement("a");
  link.href = URL.createObjectURL(blob);
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

export function SourceTransfer({ rows }: { rows: SourceRead[] }) {
  const [open, setOpen] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  return (
    <>
      <Button
        variant="white"
        disabled={!rows.length}
        onClick={() =>
          download(
            "sources.json",
            rows.map((row) => definition.parse(row)),
          )
        }
      >
        Export visible
      </Button>
      <Button variant="white" onClick={() => setOpen(true)}>
        Import sources
      </Button>
      {open && (
        <ImportSources
          uncertain={uncertain}
          setUncertain={setUncertain}
          close={() => setOpen(false)}
        />
      )}
    </>
  );
}

function ImportSources({
  close,
  uncertain,
  setUncertain,
}: {
  close: () => void;
  uncertain: boolean;
  setUncertain: (value: boolean) => void;
}) {
  const query = useQueryClient();
  const mutation = useReferenceImportSources();
  const [draft, setDraft] = useState("");
  const [reading, setReading] = useState(false);
  const [error, setError] = useState("");
  const [preview, setPreview] = useState<{ sources: SourceCreate[]; results: string[] }>();
  const [success, setSuccess] = useState("");
  const [reviewed, setReviewed] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const pending = reading || refreshing || mutation.isPending;

  function edit(value: string) {
    setPreview(undefined);
    setError("");
    setDraft(value);
  }

  function upload(file: File) {
    edit("");
    if (file.size > maxBytes) {
      setError("Choose a JSON file up to 4 MiB.");
      return;
    }
    const reader = new FileReader();
    setReading(true);
    reader.onload = () => {
      if (typeof reader.result === "string") edit(reader.result);
    };
    reader.onerror = () => setError("Could not read the file.");
    reader.onloadend = () => setReading(false);
    reader.readAsText(file);
  }

  function validate() {
    let input: unknown;
    try {
      input = JSON.parse(draft);
    } catch {
      setError("Enter a valid JSON array of source definitions.");
      return;
    }
    const parsed = catalog.safeParse(input);
    if (!parsed.success) {
      const issue = parsed.error.issues[0];
      const [row, field] = issue.path;
      setError(
        typeof row === "number"
          ? `Check row ${row + 1}${field ? ", field " + String(field) : ""}. Compare the fields with the template.`
          : "Enter a JSON array of 1 to 500 source definitions.",
      );
      return;
    }
    void submit(parsed.data, false);
  }

  async function submit(sources: SourceCreate[], apply: boolean) {
    setError("");
    setPreview(undefined);
    setReviewed(false);
    const data = { sources, apply };
    if (new Blob([JSON.stringify(data)]).size > maxBytes) {
      setError("Split the catalog into smaller batches under 4 MiB.");
      return;
    }
    try {
      const response = await mutation.mutateAsync({ data });
      if (response.status !== 200 || response.data.results.length !== sources.length)
        throw new Error();
      const { results, applied } = response.data;
      if (applied) {
        setUncertain(false);
        void refreshSources(query);
        const added = results.filter((status) => status === "new").length;
        setSuccess(
          `Added ${added} source${added === 1 ? "" : "s"}. Skipped ${(preview?.sources.length ?? sources.length) - added} unchanged.`,
        );
      } else {
        if (apply)
          setError(
            "The catalog changed. Nothing saved. Preview again to review the latest results.",
          );
        else {
          if (uncertain || results.includes("unchanged")) {
            setRefreshing(true);
            try {
              await refreshSources(query, true);
            } catch {
              setError("Could not refresh the catalog. Preview again before confirming.");
              return;
            } finally {
              setRefreshing(false);
            }
          }
          setPreview({ sources, results });
        }
      }
    } catch (err) {
      if (apply && !(err instanceof ApiError && err.status === 403)) setUncertain(true);
      setError(
        err instanceof ApiError && err.status === 403
          ? "Source maintainer permission is required."
          : apply
            ? "Could not confirm the import. Preview again before retrying."
            : "Preview failed. Check the source definitions and try again.",
      );
    }
  }

  const blocked = preview?.results.some((status) => status !== "new" && status !== "unchanged");
  const count = preview?.results.filter((status) => status === "new").length ?? 0;
  return (
    <Drawer
      opened
      position="right"
      size="lg"
      title="Import sources"
      onClose={() => {
        if (!pending) close();
      }}
      withCloseButton={!pending}
    >
      {success ? (
        <Stack>
          <Alert color="green">{success}</Alert>
          <Button onClick={close}>Done</Button>
        </Stack>
      ) : (
        <Stack>
          <Text size="sm">
            Upload or paste up to 500 sources (4 MiB). Use URLs on registered provider hosts without
            credentials. Import adds definitions only. Edit existing sources in the catalog.
          </Text>
          <Group>
            <Button
              disabled={pending}
              variant="light"
              onClick={() => download("source-template.json", template)}
            >
              Download template
            </Button>
            <Button
              disabled={pending || !!draft}
              variant="subtle"
              onClick={() => edit(JSON.stringify(template, null, 2))}
            >
              Use template
            </Button>
          </Group>
          <label>
            Upload JSON
            <input
              disabled={pending}
              type="file"
              accept=".json,application/json"
              onChange={(event) => {
                const file = event.currentTarget.files?.[0];
                if (file) upload(file);
                event.currentTarget.value = "";
              }}
            />
          </label>
          <Textarea
            label="Source definitions"
            rows={9}
            disabled={pending}
            value={draft}
            onChange={(event) => edit(event.currentTarget.value)}
          />
          {error && <Alert color="red">{error}</Alert>}
          {uncertain && (
            <Alert color="orange">
              Preview shows the current catalog and cannot prove whether the previous import
              succeeded. Compare your submission with{" "}
              <Anchor href="/admin/reference/sources" target="_blank" rel="noopener noreferrer">
                Reference Sources (opens in a new tab)
              </Anchor>{" "}
              before retrying. If unsure, stop and investigate.
            </Alert>
          )}
          <Button disabled={!draft || pending} loading={pending} onClick={validate}>
            Preview import
          </Button>
          {preview && (
            <>
              <Text>
                {count} new. {preview.results.filter((status) => status === "unchanged").length}{" "}
                unchanged will be skipped.
              </Text>
              {blocked && (
                <Alert color="orange">
                  Import blocked. Correct or remove invalid and conflicting rows, then preview
                  again.
                </Alert>
              )}
              {count > 0 && !blocked && uncertain && (
                <Checkbox
                  label="I reviewed the current catalog and verified the new rows are still needed."
                  checked={reviewed}
                  onChange={(event) => setReviewed(event.currentTarget.checked)}
                />
              )}
              {count > 0 && !blocked && (
                <Button
                  disabled={uncertain && !reviewed}
                  onClick={() =>
                    void submit(
                      preview.sources.filter((_, i) => preview.results[i] === "new"),
                      true,
                    )
                  }
                >
                  Confirm import
                </Button>
              )}
              <Table>
                <Table.Thead>
                  <Table.Tr>
                    <Table.Th>Row</Table.Th>
                    <Table.Th>Source</Table.Th>
                    <Table.Th>Result</Table.Th>
                    <Table.Th>Action</Table.Th>
                  </Table.Tr>
                </Table.Thead>
                <Table.Tbody>
                  {preview.sources.map((row, index) => (
                    <Table.Tr key={index}>
                      <Table.Td>{index + 1}</Table.Td>
                      <Table.Td>
                        {row.layer} ({row.state ?? "Federal"})
                      </Table.Td>
                      <Table.Td>{preview.results[index]}</Table.Td>
                      <Table.Td>
                        <Button
                          size="compact-xs"
                          variant="subtle"
                          aria-label={`Remove row ${index + 1}`}
                          onClick={() =>
                            edit(
                              JSON.stringify(
                                preview.sources.filter((_, i) => i !== index),
                                null,
                                2,
                              ),
                            )
                          }
                        >
                          Remove
                        </Button>
                      </Table.Td>
                    </Table.Tr>
                  ))}
                </Table.Tbody>
              </Table>
            </>
          )}
        </Stack>
      )}
    </Drawer>
  );
}
