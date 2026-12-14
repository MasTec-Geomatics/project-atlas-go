import { Alert, Button, Checkbox, Drawer, Select, Stack, Textarea, TextInput } from "@mantine/core";
import { useForm } from "@tanstack/react-form";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { z } from "zod";

import { ApiError } from "@/api/fetcher";
import {
  getReferenceListLayersQueryKey,
  getReferenceListSourceChecksQueryKey,
  getReferenceListSourcesQueryKey,
  useReferenceCreateSource,
  useReferenceUpdateSource,
  type SourceRead,
} from "@/api/generated";

const fields = [
  { name: "layer", label: "Layer", placeholder: "hydro.wetlands" },
  { name: "state", label: "State", placeholder: "Leave blank for federal coverage" },
  { name: "download_url", label: "Provider URL", placeholder: "https://provider.example.org/data" },
  { name: "format", label: "Format", placeholder: "GPKG" },
  { name: "source_layer", label: "Internal layer" },
  { name: "file_name", label: "Filename or archive member" },
  { name: "license", label: "License" },
  { name: "attribution", label: "Attribution" },
] as const;

const attributeFilters = z.record(z.string().min(1), z.array(z.string()).min(1));

function filters(value: string): Record<string, string[]> | null {
  if (value.trim() === "") return null;
  return attributeFilters.parse(JSON.parse(value));
}

const schema = z.object({
  layer: z.string().regex(/^[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*$/, "Enter a schema and layer name."),
  state: z.string().regex(/^(?:[A-Z]{2})?$/, "Enter a two-letter state code."),
  download_url: z.string().startsWith("https://", "Enter an HTTPS source URL."),
  access_type: z.enum(["file", "service", "share"]),
  format: z.string().min(1, "Enter a source format."),
  source_layer: z.string(),
  file_name: z.string(),
  license: z.string(),
  attribution: z.string(),
  filters: z.string().refine((value) => {
    try {
      filters(value);
      return true;
    } catch {
      return false;
    }
  }, "Use a JSON object with field names and arrays of allowed values."),
  clip_to_state: z.boolean(),
  is_enabled: z.boolean(),
  is_heavy: z.boolean(),
});

type Values = z.input<typeof schema>;

function defaults(source: SourceRead | null): Values {
  const access = source?.access_type;
  return {
    layer: source?.layer ?? "",
    state: source?.state ?? "",
    download_url: source?.download_url ?? "",
    access_type: access === "service" || access === "share" ? access : "file",
    format: source?.format ?? "",
    source_layer: source?.source_layer ?? "",
    file_name: source?.file_name ?? "",
    license: source?.license ?? "",
    attribution: source?.attribution ?? "",
    filters: source?.keep ? JSON.stringify(source.keep, null, 2) : "",
    clip_to_state: source?.clip_to_state ?? false,
    is_enabled: source?.is_enabled ?? true,
    is_heavy: source?.is_heavy ?? false,
  };
}

const flags = [
  { name: "clip_to_state", label: "Clip to the state boundary" },
  { name: "is_enabled", label: "Enabled" },
  { name: "is_heavy", label: "Heavy" },
] as const;

export function SourceEditor({
  source: initialSource,
  close,
}: {
  source: SourceRead | null;
  close: () => void;
}) {
  const [source] = useState(initialSource);
  const mounted = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const query = useQueryClient();
  const create = useReferenceCreateSource();
  const revise = useReferenceUpdateSource();
  const [message, setMessage] = useState<string>();
  const form = useForm({
    defaultValues: defaults(source),
    validators: { onSubmit: schema },
    onSubmit: async ({ value }) => {
      setMessage(undefined);
      const { layer, state, filters: filterText, ...settings } = value;
      const data = {
        ...settings,
        source_layer: settings.source_layer || null,
        file_name: settings.file_name || null,
        license: settings.license || null,
        attribution: settings.attribution || null,
        keep: filters(filterText),
      };
      try {
        if (source) {
          if (!Number.isSafeInteger(source.revision_id) || source.revision_id < 1) {
            setMessage("Source revision unavailable. Reload the catalog before editing.");
            return;
          }
          await revise.mutateAsync({
            sourceId: source.id,
            data: { ...data, revision_id: source.revision_id },
          });
        } else {
          await create.mutateAsync({ data: { ...data, layer, state: state || null } });
        }
        await Promise.all([
          query.invalidateQueries({ queryKey: getReferenceListSourcesQueryKey() }),
          query.invalidateQueries({ queryKey: getReferenceListLayersQueryKey() }),
          query.invalidateQueries({ queryKey: getReferenceListSourceChecksQueryKey() }),
        ]);
        if (mounted.current) close();
      } catch (error) {
        if (source && error instanceof ApiError && error.status === 409) {
          setMessage(
            "This source changed while you were editing. Copy your edits, then reopen the source to review the latest version.",
          );
          await query.invalidateQueries({ queryKey: getReferenceListSourcesQueryKey() });
          return;
        }
        if (
          error instanceof ApiError &&
          typeof error.body === "object" &&
          error.body &&
          "detail" in error.body &&
          typeof error.body.detail === "string"
        ) {
          setMessage(error.body.detail);
        } else {
          setMessage("The source could not be saved.");
        }
      }
    },
  });

  return (
    <Drawer opened onClose={close} title={source ? "Edit source" : "Add source"} position="right">
      <form
        onSubmit={(event) => {
          event.preventDefault();
          void form.handleSubmit();
        }}
      >
        <Stack>
          {message && <Alert color="red">{message}</Alert>}
          <form.Field name="access_type">
            {(field) => (
              <Select
                label="Access"
                value={field.state.value}
                onChange={(value) => {
                  if (value === "file" || value === "service" || value === "share")
                    field.handleChange(value);
                }}
                data={[
                  { value: "file", label: "File download" },
                  { value: "service", label: "GIS service" },
                  { value: "share", label: "Managed share" },
                ]}
                allowDeselect={false}
              />
            )}
          </form.Field>
          {fields.map(({ name, label, ...options }) => (
            <form.Field name={name} key={name}>
              {(field) => (
                <TextInput
                  label={label}
                  {...options}
                  readOnly={!!source && (name === "layer" || name === "state")}
                  value={field.state.value}
                  onChange={(event) => field.handleChange(event.currentTarget.value)}
                  onBlur={field.handleBlur}
                  error={field.state.meta.errors[0]?.message}
                />
              )}
            </form.Field>
          ))}
          <form.Field name="filters">
            {(field) => (
              <Textarea
                label="Attribute filters"
                placeholder={'{"STATEFP": ["48"]}'}
                value={field.state.value}
                onChange={(event) => field.handleChange(event.currentTarget.value)}
                onBlur={field.handleBlur}
                error={field.state.meta.errors[0]?.message}
              />
            )}
          </form.Field>
          {flags.map(({ name, label }) => (
            <form.Field name={name} key={name}>
              {(field) => (
                <Checkbox
                  label={label}
                  checked={field.state.value}
                  onChange={(event) => field.handleChange(event.currentTarget.checked)}
                />
              )}
            </form.Field>
          ))}
          <form.Subscribe selector={(state) => state.isSubmitting}>
            {(pending) => (
              <Button type="submit" loading={pending}>
                Save source
              </Button>
            )}
          </form.Subscribe>
        </Stack>
      </form>
    </Drawer>
  );
}
