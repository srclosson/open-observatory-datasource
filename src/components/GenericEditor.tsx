import React, { useEffect, useMemo, useState } from 'react';
import { css } from '@emotion/css';
import { GrafanaTheme2, TimeRange } from '@grafana/data';
import {
  Alert,
  Button,
  Combobox,
  ComboboxOption,
  Icon,
  InlineField,
  Input,
  MultiCombobox,
  RadioButtonGroup,
  Stack,
  Text,
  TextArea,
  useStyles2,
} from '@grafana/ui';
import { DataSource } from '../datasource';
import { applyCandidate, errorMessage, isRunnable, joinUrl, labelName, splitUrl } from '../genericSpec';
import { Candidate, DetectedField, Detection, GenericSpec, MyQuery } from '../types';

interface Props {
  query: MyQuery;
  onChange: (query: MyQuery) => void;
  onRunQuery: () => void;
  datasource: DataSource;
  range?: TimeRange;
  /** Run Fetch sample on mount when the spec has a URL but no fields yet (catalog picks). */
  autoFetch?: boolean;
}

type Response = NonNullable<GenericSpec['response']>;

const FORMATS = [
  { label: 'JSON', value: 'json' },
  { label: 'CSV', value: 'csv' },
];

// 'auto' stands in for an empty format (the backend then tries ISO, epoch s/ms, date).
// Values match the backend's format names (pkg/connectors/declarative/timeformats.go).
const TIME_FORMATS: Array<ComboboxOption<string>> = [
  { label: 'Auto', value: 'auto', description: 'ISO 8601, epoch seconds or milliseconds, or YYYY-MM-DD' },
  { label: 'ISO 8601 date-time', value: 'date-iso', description: '2024-01-31T13:45:00Z, 2024-01-31 13:45' },
  { label: 'Date (YYYY-MM-DD)', value: 'date', description: 'also 2024/01/31' },
  { label: 'Year-month', value: 'year-month', description: '2024-01, 2024/01, 202401' },
  { label: 'Day/month/year', value: 'dmy', description: '31/01/2024, 31-01-24, 31012024' },
  { label: 'Month/day/year', value: 'mdy', description: '01/31/2024, 1/31/24' },
  { label: 'Month name', value: 'month-name', description: 'Jan-24, January 2024, janvier 2024' },
  { label: 'Quarter', value: 'quarter', description: '2024Q1, Q1 2024, 2024-T1' },
  { label: 'Fiscal year', value: 'fiscal-year', description: '2024-25, 2024/2025 (starts April 1)' },
  { label: 'Year (YYYY)', value: 'year' },
  { label: 'yyyyMMdd', value: 'yyyyMMdd', description: '20240131' },
  { label: 'yyyyMMddHH', value: 'yyyyMMddHH', description: '2024013113' },
  { label: 'Epoch seconds', value: 'epoch' },
  { label: 'Epoch milliseconds', value: 'epoch-ms' },
];

const FORMAT_LABEL: Record<string, string> = Object.fromEntries(TIME_FORMATS.map((f) => [f.value, f.label ?? f.value]));

const pct = (r: number) => `${Math.round(r * 100)}%`;

/** The time format that reads the most sampled values of a field, if any. */
function bestFormat(f?: DetectedField): { format: string; ratio: number } | undefined {
  const entries = Object.entries(f?.formats ?? {}).sort((a, b) => b[1] - a[1]);
  return entries.length ? { format: entries[0][0], ratio: entries[0][1] } : undefined;
}

/** Time field options grouped by how likely each field is to be the time. */
function timeOptions(c: Candidate | undefined, current?: string): Array<ComboboxOption<string>> {
  const fields = c?.fields ?? [];
  const eg = (f: DetectedField) => (f.example ? `e.g. ${f.example}` : undefined);
  const opts: Array<ComboboxOption<string>> = [
    ...fields
      .filter((f) => f.kind === 'time')
      .map((f) => ({
        label: f.path,
        value: f.path,
        group: 'Detected as time',
        description: [FORMAT_LABEL[f.timeFormat ?? 'auto'] ?? f.timeFormat, eg(f), f.note].filter(Boolean).join(' · '),
      })),
    ...fields
      .filter((f) => f.maybeTime)
      .map((f) => ({
        label: f.path,
        value: f.path,
        group: 'Might be time',
        description: ['named like time, but no format reads it', eg(f)].filter(Boolean).join(' · '),
      })),
    ...fields
      .filter((f) => f.kind !== 'time' && !f.maybeTime)
      .map((f) => ({
        label: f.path,
        value: f.path,
        group: 'Other fields',
        description: [f.kind, eg(f)].filter(Boolean).join(' · '),
      })),
  ];
  if (current && !opts.some((o) => o.value === current)) {
    opts.unshift({ label: current, value: current, description: 'current' });
  }
  return opts;
}

/** Explains when the chosen time format doesn't read the sampled values. */
function timeCheck(
  f: DetectedField | undefined,
  format: string
): { severity: 'warning' | 'info'; text: string } | undefined {
  if (!f) {
    return undefined;
  }
  const ratio = f.formats?.[format] ?? 0;
  const label = FORMAT_LABEL[format] ?? format;
  if (ratio === 0) {
    const best = bestFormat(f);
    const hint =
      best && best.format !== format
        ? ` ${FORMAT_LABEL[best.format] ?? best.format} reads ${pct(best.ratio)} of them.`
        : ' Pick another field, or the format its values use.';
    return {
      severity: 'warning',
      text: `None of the sampled "${f.path}" values${f.example ? ` (e.g. ${f.example})` : ''} read as ${label}.${hint}`,
    };
  }
  if (ratio < 1) {
    const miss = f.misses?.[format];
    return {
      severity: 'info',
      text: `${pct(ratio)} of sampled "${f.path}" values read as ${label}; rows that don't${miss ? ` (e.g. ${miss})` : ''} will be skipped.`,
    };
  }
  if (f.note && f.timeFormat === format) {
    return { severity: 'info', text: `"${f.path}": ${f.note}.` };
  }
  return undefined;
}

const URL_TIP =
  'Full URL of a JSON or CSV endpoint. Use $__from / $__to (optionally :yyyy-MM-dd, :epoch or :epoch-ms) for the ' +
  'dashboard time range, and ${apiKey} for the API key set on the datasource.';

/** Field options for a detected row set, preferred kinds first, with examples. */
function fieldOptions(c: Candidate | undefined, prefer: string[], current?: string): Array<ComboboxOption<string>> {
  const fields = [...(c?.fields ?? [])].sort(
    (a, b) => Number(prefer.includes(b.kind)) - Number(prefer.includes(a.kind))
  );
  const opts = fields.map((f) => ({
    label: f.path,
    value: f.path,
    description: f.example ? `${f.kind} · e.g. ${f.example}` : f.kind,
  }));
  if (current && !opts.some((o) => o.value === current)) {
    opts.unshift({ label: current, value: current, description: 'current' });
  }
  return opts;
}

export function GenericEditor({ query, onChange, onRunQuery, datasource, range, autoFetch }: Props) {
  const styles = useStyles2(getStyles);
  const spec = useMemo(() => query.spec ?? {}, [query.spec]);
  const response: Response = spec.response ?? {};

  const [url, setUrl] = useState(joinUrl(query.spec));
  const [detection, setDetection] = useState<Detection>();
  const [selected, setSelected] = useState(0);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();
  const [showImport, setShowImport] = useState(false);
  const [yaml, setYaml] = useState('');

  const candidate = detection?.candidates[selected];

  const setSpec = (next: GenericSpec) => {
    onChange({ ...query, spec: next });
    onRunQuery();
  };
  const setResponse = (patch: Partial<Response>) => setSpec({ ...spec, response: { ...response, ...patch } });

  const specWithUrl = (): GenericSpec => {
    const { baseUrl, path } = splitUrl(url);
    return { ...spec, baseUrl, request: { ...spec.request, path } };
  };

  const commitUrl = () => {
    if (url !== joinUrl(spec)) {
      setSpec(specWithUrl());
    }
  };

  const fetchSample = async () => {
    const draft = specWithUrl();
    setLoading(true);
    setError(undefined);
    try {
      const det = await datasource.postResource<Detection>(
        'generic/sample',
        { spec: draft, from: range?.from.valueOf(), to: range?.to.valueOf() },
        { showErrorAlert: false }
      );
      // Keep the user's choices if they still fit this response.
      const keep = det.candidates.findIndex(
        (c) => c.list === (draft.response?.list ?? '') && c.fields.some((f) => f.path === draft.response?.value?.path)
      );
      const idx = keep >= 0 ? keep : 0;
      const withFormat: GenericSpec = { ...draft, response: { ...draft.response, format: det.format } };
      setDetection(det);
      setSelected(idx);
      setSpec(keep >= 0 ? withFormat : applyCandidate(withFormat, det.candidates[idx]));
    } catch (e) {
      setDetection(undefined);
      setError(errorMessage(e));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (autoFetch && url && !isRunnable(query.spec)) {
      const t = setTimeout(fetchSample, 0);
      return () => clearTimeout(t);
    }
    return undefined;
    // Only on mount: the parent remounts this editor (key) when the URL changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const importYaml = async () => {
    setError(undefined);
    try {
      const imported = await datasource.postResource<GenericSpec>(
        'generic/import',
        { yaml },
        { showErrorAlert: false }
      );
      setUrl(joinUrl(imported));
      setDetection(undefined);
      setShowImport(false);
      setSpec(imported);
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  const timeIssue = timeCheck(
    candidate?.fields.find((f) => f.path === response.timestamp?.path),
    response.timestamp?.format || 'auto'
  );
  const labelPaths = Object.values(response.labels ?? {}).map((l) => l.path);
  const previewCols = [response.timestamp?.path, response.value?.path, ...labelPaths].filter((p): p is string => !!p);

  return (
    <Stack direction="column" gap={0}>
      <Stack gap={0} alignItems="flex-start">
        <InlineField label="URL" labelWidth={14} grow tooltip={URL_TIP}>
          <Input
            id="generic-url"
            value={url}
            placeholder="https://api.example.org/v1/data?start=$__from:yyyy-MM-dd"
            onChange={(e) => setUrl(e.currentTarget.value)}
            onBlur={commitUrl}
          />
        </InlineField>
        <InlineField label="Format" tooltip="Detected automatically by Fetch sample">
          <RadioButtonGroup
            options={FORMATS}
            value={response.format || 'json'}
            onChange={(format) => setResponse({ format })}
          />
        </InlineField>
        <Button
          variant="secondary"
          icon={loading ? 'spinner' : 'search'}
          disabled={!url || loading}
          onClick={fetchSample}
        >
          Fetch sample
        </Button>
      </Stack>

      {error && (
        <Alert severity="error" title="Couldn't use this URL" onRemove={() => setError(undefined)}>
          {error}
        </Alert>
      )}

      <InlineField label="Rows" labelWidth={14} tooltip="Which list in the response holds the data points">
        {detection ? (
          <Combobox
            id="generic-rows"
            width={48}
            options={detection.candidates.map((c, i) => ({
              label: c.label,
              value: String(i),
              description: `${c.rows} rows · ${c.fields.length} fields`,
            }))}
            value={String(selected)}
            onChange={(o) => {
              const i = Number(o.value);
              setSelected(i);
              setSpec(applyCandidate(spec, detection.candidates[i]));
            }}
          />
        ) : (
          <Input
            id="generic-rows"
            width={48}
            value={response.list ?? ''}
            placeholder="Fetch a sample to choose, or type a path like items[*]"
            onChange={(e) =>
              onChange({ ...query, spec: { ...spec, response: { ...response, list: e.currentTarget.value } } })
            }
            onBlur={onRunQuery}
          />
        )}
      </InlineField>

      <Stack gap={0}>
        <InlineField label="Time" labelWidth={14}>
          <Combobox
            id="generic-time"
            width={32}
            createCustomValue
            placeholder="Time field"
            options={timeOptions(candidate, response.timestamp?.path)}
            value={response.timestamp?.path ?? null}
            onChange={(o) => {
              const f = candidate?.fields.find((x) => x.path === o.value);
              const best = bestFormat(f);
              const format = f?.timeFormat ?? (best && best.ratio >= 0.5 ? best.format : response.timestamp?.format);
              setResponse({ timestamp: { path: o.value, format: format === 'auto' ? undefined : format } });
            }}
          />
        </InlineField>
        <InlineField label="Time format">
          <Combobox
            id="generic-time-format"
            width={24}
            options={TIME_FORMATS}
            value={response.timestamp?.format || 'auto'}
            onChange={(o) =>
              setResponse({ timestamp: { ...response.timestamp, format: o.value === 'auto' ? undefined : o.value } })
            }
          />
        </InlineField>
      </Stack>

      {timeIssue && (
        <div className={styles.timeCheck} role="status">
          <Icon name={timeIssue.severity === 'warning' ? 'exclamation-triangle' : 'info-circle'} />
          <Text variant="bodySmall" color={timeIssue.severity === 'warning' ? 'warning' : 'secondary'}>
            {timeIssue.text}
          </Text>
        </div>
      )}

      <Stack gap={0}>
        <InlineField label="Value" labelWidth={14}>
          <Combobox
            id="generic-value"
            width={32}
            createCustomValue
            placeholder="Value field"
            options={fieldOptions(candidate, ['number'], response.value?.path)}
            value={response.value?.path ?? null}
            onChange={(o) => setResponse({ value: { path: o.value } })}
          />
        </InlineField>
        <InlineField label="Split by" tooltip="Fields whose values become separate series (labels)">
          <MultiCombobox
            id="generic-split"
            width={40}
            placeholder="Optional"
            options={fieldOptions(candidate, ['string'])}
            value={labelPaths}
            onChange={(items) =>
              setResponse({
                labels: items.length
                  ? Object.fromEntries(items.map((i) => [labelName(i.value), { path: i.value }]))
                  : undefined,
              })
            }
          />
        </InlineField>
      </Stack>

      {candidate && previewCols.length > 0 && (
        <table className={styles.preview} aria-label="Sample preview">
          <thead>
            <tr>
              {previewCols.map((p) => (
                <th key={p}>{p}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {candidate.preview.map((row, i) => (
              <tr key={i}>
                {previewCols.map((p) => (
                  <td key={p}>{row[p] ?? '—'}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <div>
        <Button variant="secondary" fill="text" size="sm" icon="import" onClick={() => setShowImport(!showImport)}>
          Import YAML spec
        </Button>
        {showImport && (
          <Stack direction="column" gap={1}>
            <TextArea
              aria-label="YAML spec"
              rows={8}
              value={yaml}
              placeholder={'base_url: https://...\nrequest: {path: /data}\nresponse:\n  list: items[*]\n  ...'}
              onChange={(e) => setYaml(e.currentTarget.value)}
            />
            <div>
              <Button size="sm" disabled={!yaml.trim()} onClick={importYaml}>
                Import
              </Button>
            </div>
          </Stack>
        )}
      </div>
    </Stack>
  );
}

// Lines content up with the inputs after a labelWidth={14} label (14 grid units of 8px, plus the gap).
const LABEL_INDENT = 14 * 8 + 4;

const getStyles = (theme: GrafanaTheme2) => ({
  timeCheck: css({
    display: 'flex',
    alignItems: 'flex-start',
    gap: theme.spacing(0.5),
    margin: theme.spacing(0, 0, 0.5, 0),
    marginLeft: LABEL_INDENT,
    maxWidth: 720,
    color: theme.colors.text.secondary,
  }),
  preview: css({
    margin: theme.spacing(0.5, 0, 1, 0),
    marginLeft: LABEL_INDENT,
    fontSize: theme.typography.bodySmall.fontSize,
    borderCollapse: 'collapse',
    'th, td': {
      padding: theme.spacing(0.25, 1),
      borderBottom: `1px solid ${theme.colors.border.weak}`,
      textAlign: 'left',
      whiteSpace: 'nowrap',
      maxWidth: 240,
      overflow: 'hidden',
      textOverflow: 'ellipsis',
    },
    th: { color: theme.colors.text.secondary, fontWeight: theme.typography.fontWeightMedium },
  }),
});
