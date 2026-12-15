import {
  Alert,
  Autocomplete,
  Progress,
  Text,
  Button,
  Checkbox,
  Drawer,
  Select,
  Stack,
  Textarea,
  TextInput,
} from "@mantine/core";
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
  useReferenceListStates,
  type CheckEvent,
  type CheckRequest,
  type CheckResult,
  type SourceRead,
} from "@/api/generated";

import { checkSource } from "@/api/sourceChecks";
import { percentDone, stageText } from "./progressText";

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

function automaticClip({ state, layer }: Values) {
  return state ? undefined : layer !== "boundaries.states";
}

const flags = [
  { name: "is_enabled", label: "Enabled" },
  {
    name: "is_heavy",
    label: "Heavy",
    description: "New loads using this source count toward the limit on concurrent heavy loads.",
  },
] as const;

function matchesTemplate(name: string, template: string) {
  const [prefix, suffix] = template.split("{county}");
  if (suffix === undefined) return name === template;
  return (
    name.startsWith(prefix) &&
    name.endsWith(suffix) &&
    /^[0-9a-z]+$/i.test(name.slice(prefix.length, name.length - suffix.length))
  );
}

function requestFor(values: Values, sample: string): CheckRequest {
  const service = values.access_type === "service";
  return {
    layer: values.layer,
    state: values.state || sample,
    download_url: values.download_url,
    access_type: values.access_type,
    file_name: values.file_name || null,
    format: service ? values.format : "",
    source_layer: service && values.format === "WFS" ? values.source_layer : undefined,
  };
}

function canCheck(request: CheckRequest) {
  return (
    schema.shape.layer.safeParse(request.layer).success &&
    /^[A-Z]{2}$/.test(request.state) &&
    request.download_url.startsWith("https://") &&
    (request.access_type !== "share" || !!request.file_name) &&
    (request.access_type !== "service" || !!request.format) &&
    (request.format !== "WFS" || !!request.source_layer)
  );
}

function useLinkCheck() {
  const active = useRef<AbortController | null>(null);
  const [busy, setBusy] = useState(false);
  const [event, setEvent] = useState<CheckEvent>();
  const [error, setError] = useState<string>();
  useEffect(() => () => active.current?.abort(), []);

  function reset() {
    active.current?.abort();
    active.current = null;
    setBusy(false);
    setError(undefined);
    setEvent(undefined);
  }

  async function run(request: CheckRequest, apply: (result: CheckResult) => void) {
    reset();
    const controller = new AbortController();
    active.current = controller;
    setBusy(true);
    try {
      await checkSource(request, controller.signal, (next) => {
        if (controller.signal.aborted) return;
        setEvent(next);
        if (next.stage === "done" && next.result) apply(next.result);
      });
    } catch (cause) {
      if (controller.signal.aborted) return;
      if (cause instanceof ApiError && cause.status === 422) {
        setError("Check the registered provider, layer, state and access settings.");
      } else {
        setError(cause instanceof Error ? cause.message : "The link could not be checked.");
      }
    } finally {
      if (!controller.signal.aborted) {
        active.current = null;
        setBusy(false);
      }
    }
  }
  return { busy, error, event, reset, run };
}

function Discovery({
  values,
  result,
  select,
}: {
  values: Values;
  result: CheckResult;
  select: (name: string) => void;
}) {
  const selected =
    (values.access_type === "service" && result.layers.length === 1
      ? result.layers[0]
      : undefined) ??
    result.layers.find((layer) => matchesTemplate(layer.name, values.source_layer)) ??
    (values.access_type === "file"
      ? result.layers.find(
          (layer) => layer.name.toLowerCase() === values.source_layer.toLowerCase(),
        )
      : undefined) ??
    (!values.source_layer ? result.layers[0] : undefined);
  return (
    <>
      <Text size="sm">
        Found {result.format} · {result.layers.length} dataset{" "}
        {result.layers.length === 1 ? "layer" : "layers"}
      </Text>
      {values.access_type === "file" && (result.layers.length > 1 || !selected) && (
        <Select
          label="Dataset layer"
          data={result.layers.map((layer) => layer.name)}
          value={selected?.name ?? null}
          searchable
          allowDeselect={false}
          onChange={(value) => {
            if (value) select(value);
          }}
        />
      )}
      {selected ? (
        <Stack gap={2}>
          <Text size="sm" fw={600}>
            Fields in {selected.name}
          </Text>
          <Text size="sm" aria-label="Fields" style={{ overflowWrap: "anywhere" }}>
            {selected.fields.join(", ") || "No attributes"}
          </Text>
        </Stack>
      ) : (
        <Text size="sm">
          Check the internal layer against the sample layers (
          {result.layers.map((layer) => layer.name).join(", ")}).
        </Text>
      )}
    </>
  );
}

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
  const check = useLinkCheck();
  const beforeDiscovery = useRef<
    (Pick<Values, "format" | "source_layer"> & { selectedLayer?: string }) | null
  >(null);
  const [sample, setSample] = useState("");
  // The sources page already fetches states. Keep manual entry available while it loads.
  const states = useReferenceListStates({ query: { enabled: false } });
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
        clip_to_state: automaticClip(value) ?? settings.clip_to_state,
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

  // A picker choice belongs to the link and can survive a different sample.
  function changeLink(sampleOnly = false) {
    check.reset();
    const original = beforeDiscovery.current;
    if (original) {
      form.setFieldValue("format", original.format);
      const selection = sampleOnly ? original.selectedLayer : undefined;
      form.setFieldValue("source_layer", selection ?? original.source_layer);
      if (!selection) beforeDiscovery.current = null;
    }
  }

  return (
    <Drawer
      opened
      onClose={() => {
        check.reset();
        close();
      }}
      title={source ? "Edit source" : "Add source"}
      position="right"
    >
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (!check.busy) void form.handleSubmit();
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
                  if (value === "file" || value === "service" || value === "share") {
                    changeLink();
                    field.handleChange(value);
                  }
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
                  onChange={(event) => {
                    if (name === "format" || name === "source_layer") {
                      if (beforeDiscovery.current) {
                        beforeDiscovery.current[name] = event.currentTarget.value;
                        if (name === "source_layer") delete beforeDiscovery.current.selectedLayer;
                      }
                      check.reset();
                    } else if (name !== "license" && name !== "attribution") changeLink();
                    field.handleChange(event.currentTarget.value);
                  }}
                  onBlur={field.handleBlur}
                  error={field.state.meta.errors[0]?.message}
                />
              )}
            </form.Field>
          ))}
          <form.Subscribe selector={(state) => state.values}>
            {(values) => {
              const request = requestFor(values, sample);
              const progress = check.event;
              const percent = percentDone(progress?.progress_done, progress?.progress_total);
              return (
                <>
                  {!values.state && (
                    <Autocomplete
                      label="Check with"
                      description="Two-letter state for this sample only. Coverage stays federal."
                      data={
                        states.data?.status === 200
                          ? states.data.data.map((state) => state.code)
                          : []
                      }
                      value={sample}
                      onChange={(value) => {
                        changeLink(true);
                        setSample(value.toUpperCase());
                      }}
                    />
                  )}
                  {values.access_type === "service" && (
                    <Text size="sm">
                      Use ESRIJSON or GeoJSON for ArcGIS. For WFS, enter WFS and the internal layer.
                    </Text>
                  )}
                  {check.busy ? (
                    <>
                      <Progress
                        value={percent ?? 100}
                        animated={percent === null}
                        aria-label="Check link progress"
                      />
                      <Text role="status" size="sm">
                        {stageText(
                          progress?.stage,
                          progress?.progress_done,
                          progress?.progress_total,
                        ) ?? "Opening the link"}
                      </Text>
                      <Button type="button" variant="default" onClick={check.reset}>
                        Cancel check
                      </Button>
                    </>
                  ) : (
                    <Button
                      type="button"
                      variant="light"
                      disabled={!canCheck(request)}
                      onClick={() => {
                        void check.run(request, (result) => {
                          if (values.access_type !== "service") {
                            beforeDiscovery.current ??= {
                              format: values.format,
                              source_layer: values.source_layer,
                            };
                            form.setFieldValue("format", result.format);
                          }
                          if (
                            values.access_type === "file" &&
                            !values.source_layer &&
                            result.layers.length > 1
                          ) {
                            form.setFieldValue("source_layer", result.layers[0].name);
                          }
                        });
                      }}
                    >
                      Check link
                    </Button>
                  )}
                  {check.error && <Alert color="red">{check.error}</Alert>}
                  {progress?.stage === "done" && progress.result && (
                    <Discovery
                      values={values}
                      result={progress.result}
                      select={(name) => {
                        if (beforeDiscovery.current) beforeDiscovery.current.selectedLayer = name;
                        form.setFieldValue("source_layer", name);
                      }}
                    />
                  )}
                </>
              );
            }}
          </form.Subscribe>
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
          <form.Subscribe selector={({ values }) => automaticClip(values)}>
            {(forced) => (
              <form.Field name="clip_to_state">
                {(field) => (
                  <Checkbox
                    label="Clip to the state boundary"
                    checked={forced ?? field.state.value}
                    disabled={forced !== undefined}
                    description={
                      forced === undefined
                        ? undefined
                        : forced
                          ? "Federal data is clipped to each state when loaded."
                          : "This layer supplies the state boundary."
                    }
                    onChange={(event) => field.handleChange(event.currentTarget.checked)}
                  />
                )}
              </form.Field>
            )}
          </form.Subscribe>
          {flags.map(({ name, ...options }) => (
            <form.Field name={name} key={name}>
              {(field) => (
                <Checkbox
                  {...options}
                  checked={field.state.value}
                  onChange={(event) => field.handleChange(event.currentTarget.checked)}
                />
              )}
            </form.Field>
          ))}
          <form.Subscribe selector={(state) => state.isSubmitting}>
            {(pending) => (
              <Button type="submit" loading={pending} disabled={check.busy}>
                Save source
              </Button>
            )}
          </form.Subscribe>
        </Stack>
      </form>
    </Drawer>
  );
}
