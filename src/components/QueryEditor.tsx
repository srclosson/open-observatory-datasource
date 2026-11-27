import React, { useEffect } from 'react';
import { Combobox, ComboboxOption, InlineField, Stack, TextArea } from '@grafana/ui';
import { QueryEditorProps } from '@grafana/data';
import { DataSource } from '../datasource';
import { DEFAULT_QUERY, GENERIC_ID, MyDataSourceOptions, MyQuery, USGS_ID } from '../types';

type Props = QueryEditorProps<DataSource, MyQuery, MyDataSourceOptions>;

// Hardcoded until the backend exposes connector discovery via CallResource.
const CONNECTORS: Array<ComboboxOption<string>> = [
  { label: 'USGS Earthquakes', value: USGS_ID, description: 'Recent earthquakes from the USGS summary feeds' },
  { label: 'Generic HTTP/JSON/CSV', value: GENERIC_ID, description: 'Run a pasted connector spec (YAML)' },
];

// The USGS summary-feed buckets; must match magnitudeOptions in usgs.go.
const MAGNITUDES: Array<ComboboxOption<string>> = [
  { label: 'Significant', value: 'significant' },
  { label: 'M4.5+', value: '4.5' },
  { label: 'M2.5+', value: '2.5' },
  { label: 'M1.0+', value: '1.0' },
  { label: 'All', value: 'all' },
];

const DEFAULT_PARAMS: Record<string, Record<string, string>> = {
  [USGS_ID]: { magnitude: '2.5' },
};

const SPEC_PLACEHOLDER = `base_url: https://example.org
request: {path: /data}
response:
  format: json
  list: items[*]
  timestamp: {path: ts, format: epoch}
  value: {path: v}`;

export function QueryEditor({ query, onChange, onRunQuery }: Props) {
  // Grafana doesn't always pass getDefaultQuery() into the editor (e.g. when the
  // datasource is picked on a new panel), so fill the defaults in here too.
  const connectorId = query.connectorId ?? DEFAULT_QUERY.connectorId!;
  const params = query.params ?? DEFAULT_PARAMS[connectorId] ?? {};

  useEffect(() => {
    if (!query.connectorId) {
      const id = DEFAULT_QUERY.connectorId!;
      onChange({ ...query, connectorId: id, params: query.params ?? { ...(DEFAULT_PARAMS[id] ?? {}) } });
    }
  }, [query, onChange]);

  const update = (next: Partial<MyQuery>) => {
    onChange({ ...query, ...next });
    onRunQuery();
  };

  const onConnectorChange = (v: ComboboxOption<string>) => {
    update({ connectorId: v.value, params: { ...(DEFAULT_PARAMS[v.value] ?? {}) } });
  };

  return (
    <Stack direction="column" gap={0}>
      <Stack gap={0}>
        <InlineField label="Connector" labelWidth={14}>
          <Combobox
            id="query-editor-connector"
            options={CONNECTORS}
            value={connectorId}
            onChange={onConnectorChange}
            width={32}
          />
        </InlineField>
        {connectorId === USGS_ID && (
          <InlineField label="Magnitude" labelWidth={14} tooltip="Minimum magnitude bucket of the USGS feed">
            <Combobox
              id="query-editor-magnitude"
              options={MAGNITUDES}
              value={params.magnitude ?? '2.5'}
              onChange={(v) => update({ params: { ...params, magnitude: v.value } })}
              width={20}
            />
          </InlineField>
        )}
      </Stack>
      {connectorId === GENERIC_ID && (
        <InlineField
          label="Spec (YAML)"
          labelWidth={14}
          grow
          tooltip="Connector spec run against base_url. Runs when the field loses focus."
        >
          <TextArea
            id="query-editor-spec"
            rows={10}
            value={params.spec ?? ''}
            placeholder={SPEC_PLACEHOLDER}
            onChange={(e) => onChange({ ...query, params: { ...params, spec: e.currentTarget.value } })}
            onBlur={onRunQuery}
          />
        </InlineField>
      )}
    </Stack>
  );
}
