import React, { useEffect } from 'react';
import { Combobox, ComboboxOption, InlineField, Input, Stack, TextArea } from '@grafana/ui';
import { QueryEditorProps } from '@grafana/data';
import { DataSource } from '../datasource';
import { DATACOMMONS_ID, DEFAULT_QUERY, GENERIC_ID, MyDataSourceOptions, MyQuery, USGS_ID } from '../types';

type Props = QueryEditorProps<DataSource, MyQuery, MyDataSourceOptions>;

// Hardcoded until the backend exposes connector discovery via CallResource.
const CONNECTORS: Array<ComboboxOption<string>> = [
  { label: 'USGS Earthquakes', value: USGS_ID, description: 'Recent earthquakes from the USGS summary feeds' },
  {
    label: 'Google Data Commons',
    value: DATACOMMONS_ID,
    description: 'Public statistics (population, economy, health, climate) by place',
  },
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

// Popular Data Commons statistical variables; any DCID can be typed in.
const VARIABLES: Array<ComboboxOption<string>> = [
  { label: 'Population', value: 'Count_Person', description: 'Count_Person' },
  { label: 'Median age', value: 'Median_Age_Person', description: 'Median_Age_Person' },
  { label: 'Median income', value: 'Median_Income_Person', description: 'Median_Income_Person' },
  { label: 'Unemployment rate', value: 'UnemploymentRate_Person', description: 'UnemploymentRate_Person' },
  { label: 'Life expectancy', value: 'LifeExpectancy_Person', description: 'LifeExpectancy_Person' },
  {
    label: 'GDP (nominal)',
    value: 'Amount_EconomicActivity_GrossDomesticProduction_Nominal',
    description: 'Amount_EconomicActivity_GrossDomesticProduction_Nominal',
  },
  { label: 'Deaths', value: 'Count_Death', description: 'Count_Death' },
];

const DEFAULT_PARAMS: Record<string, Record<string, string>> = {
  [USGS_ID]: { magnitude: '2.5' },
  [DATACOMMONS_ID]: { variable: 'Count_Person', places: 'country/USA, country/IND, country/CHN' },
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
      {connectorId === DATACOMMONS_ID && (
        <Stack gap={0}>
          <InlineField
            label="Variable"
            labelWidth={14}
            tooltip="A Data Commons statistical variable DCID. Pick a preset or type any DCID from datacommons.org/tools/statvar."
          >
            <Combobox
              id="query-editor-variable"
              options={VARIABLES}
              value={params.variable ?? 'Count_Person'}
              createCustomValue
              onChange={(v) => update({ params: { ...params, variable: v.value } })}
              width={40}
            />
          </InlineField>
          <InlineField
            label="Places"
            labelWidth={14}
            grow
            tooltip="Comma-separated place DCIDs (country/USA, geoId/06), or an expression such as geoId/06<-containedInPlace+{typeOf:County}. Runs when the field loses focus."
          >
            <Input
              id="query-editor-places"
              value={params.places ?? ''}
              placeholder="country/USA, country/IND"
              onChange={(e) => onChange({ ...query, params: { ...params, places: e.currentTarget.value } })}
              onBlur={onRunQuery}
            />
          </InlineField>
        </Stack>
      )}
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
