import React, { useEffect, useState } from 'react';
import { Combobox, ComboboxOption, InlineField, Input, MultiCombobox, Stack } from '@grafana/ui';
import { QueryEditorProps } from '@grafana/data';
import { DataSource } from '../datasource';
import { GenericEditor } from './GenericEditor';
import { StatCanEditor } from './StatCanEditor';
import { CkanEditor, PORTALS } from './CkanEditor';
import { WorldBankEditor } from './WorldBankEditor';
import { NasaEditor } from './NasaEditor';
import { EcccEditor, NwsEditor } from './WeatherEditor';
import {
  BOC_ID,
  CKAN_ID,
  DATACOMMONS_ID,
  DEFAULT_QUERY,
  ECCC_ID,
  GENERIC_ID,
  MyDataSourceOptions,
  MyQuery,
  NASA_ID,
  NWS_ID,
  STATCAN_ID,
  USGS_ID,
  WORLDBANK_ID,
} from '../types';

type Props = QueryEditorProps<DataSource, MyQuery, MyDataSourceOptions>;

// Hardcoded until the backend exposes connector discovery via CallResource.
const CONNECTORS: Array<ComboboxOption<string>> = [
  { label: 'USGS Earthquakes', value: USGS_ID, description: 'Recent earthquakes from the USGS summary feeds' },
  {
    label: 'Google Data Commons',
    value: DATACOMMONS_ID,
    description: 'Public statistics (population, economy, health, climate) by place',
  },
  {
    label: 'Statistics Canada',
    value: STATCAN_ID,
    description: 'Any of ~8,000 StatCan tables: labour, prices, population, GDP, housing',
  },
  {
    label: 'Bank of Canada',
    value: BOC_ID,
    description: 'Exchange rates, interest rates, bond yields (~16,000 series)',
  },
  {
    label: 'World Bank',
    value: WORLDBANK_ID,
    description: '~29,000 indicators (GDP, population, health, energy) for every country',
  },
  {
    label: 'NASA',
    value: NASA_ID,
    description: 'Weather and solar data for any place, natural events, global temperature',
  },
  {
    label: 'US National Weather Service',
    value: NWS_ID,
    description: 'US station observations and active watches, warnings and advisories',
  },
  {
    label: 'Environment Canada weather',
    value: ECCC_ID,
    description: 'Canadian station observations and public weather alerts',
  },
  {
    label: 'Open data catalogs (CKAN)',
    value: CKAN_ID,
    description: 'Government of Canada, provinces, cities: search and chart a dataset',
  },
  { label: 'Generic HTTP/JSON/CSV', value: GENERIC_ID, description: 'Any JSON or CSV URL' },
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
  // Unemployment rate, Canada (Labour Force Survey).
  [STATCAN_ID]: {
    table: '14100287',
    tableTitle: 'Labour force characteristics, monthly, seasonally adjusted and trend-cycle',
    d2: '7',
  },
  [BOC_ID]: { series: 'FXUSDCAD,V39079' },
  [CKAN_ID]: { portal: PORTALS[0].value },
  [WORLDBANK_ID]: {
    indicator: 'NY.GDP.PCAP.CD',
    indicatorName: 'GDP per capita (current US$)',
    countries: 'CAN;USA;MEX',
  },
  [NASA_ID]: { dataset: 'power', lat: '45.42', lon: '-75.70', parameters: 'T2M' },
  [NWS_ID]: { dataset: 'observations', station: 'KNYC', variables: 'temperature' },
  [ECCC_ID]: {
    dataset: 'observations',
    station: '6106001',
    stationName: 'Ottawa/Macdonald-Cartier Interna',
    variables: 'temperature',
  },
};

/** Bank of Canada series picker: searches series and groups by name or description. */
function BocSeries({
  query,
  onChange,
  onRunQuery,
  datasource,
}: Pick<Props, 'query' | 'onChange' | 'onRunQuery' | 'datasource'>) {
  const params = query.params ?? {};
  // Labels of options seen in searches; saved series show their code until searched.
  const [labels, setLabels] = useState<Record<string, string>>({});
  const selected = (params.series ?? '')
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
    .map((v) => ({ value: v, label: labels[v] ?? v }));
  const search = async (q: string) => {
    const opts = await datasource.getResource<Array<ComboboxOption<string>>>(
      'boc/series',
      { q },
      { showErrorAlert: false }
    );
    setLabels((prev) => ({ ...prev, ...Object.fromEntries(opts.map((o) => [o.value, o.label ?? o.value])) }));
    return opts;
  };
  return (
    <InlineField
      label="Series"
      labelWidth={14}
      grow
      tooltip="Search ~16,000 Bank of Canada series (e.g. USD, overnight rate, bond yield). Groups add every series in them."
    >
      <MultiCombobox
        id="boc-series"
        options={search}
        value={selected}
        width="auto"
        minWidth={30}
        maxWidth={120}
        placeholder="Search series, e.g. exchange rate"
        onChange={(opts) => {
          setLabels((prev) => ({ ...prev, ...Object.fromEntries(opts.map((o) => [o.value, o.label ?? o.value])) }));
          onChange({ ...query, params: { ...params, series: opts.map((o) => o.value).join(',') } });
          onRunQuery();
        }}
      />
    </InlineField>
  );
}

export function QueryEditor({ query, onChange, onRunQuery, datasource, range }: Props) {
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
    update({ connectorId: v.value, params: { ...(DEFAULT_PARAMS[v.value] ?? {}) }, spec: undefined });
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
      {connectorId === STATCAN_ID && (
        <StatCanEditor
          query={{ ...query, params }}
          onChange={onChange}
          onRunQuery={onRunQuery}
          datasource={datasource}
        />
      )}
      {connectorId === BOC_ID && (
        <BocSeries query={{ ...query, params }} onChange={onChange} onRunQuery={onRunQuery} datasource={datasource} />
      )}
      {connectorId === WORLDBANK_ID && (
        <WorldBankEditor
          query={{ ...query, params }}
          onChange={onChange}
          onRunQuery={onRunQuery}
          datasource={datasource}
        />
      )}
      {connectorId === NASA_ID && (
        <NasaEditor query={{ ...query, params }} onChange={onChange} onRunQuery={onRunQuery} />
      )}
      {connectorId === NWS_ID && <NwsEditor query={{ ...query, params }} onChange={onChange} onRunQuery={onRunQuery} />}
      {connectorId === ECCC_ID && (
        <EcccEditor query={{ ...query, params }} onChange={onChange} onRunQuery={onRunQuery} datasource={datasource} />
      )}
      {connectorId === CKAN_ID && (
        <CkanEditor
          query={{ ...query, params }}
          onChange={onChange}
          onRunQuery={onRunQuery}
          datasource={datasource}
          range={range}
        />
      )}
      {connectorId === GENERIC_ID && (
        <GenericEditor
          query={query}
          onChange={onChange}
          onRunQuery={onRunQuery}
          datasource={datasource}
          range={range}
        />
      )}
    </Stack>
  );
}
