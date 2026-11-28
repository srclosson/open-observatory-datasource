import React from 'react';
import { ComboboxOption, InlineField, Input, MultiCombobox, RadioButtonGroup, Stack } from '@grafana/ui';
import { MyQuery } from '../types';

interface Props {
  query: MyQuery;
  onChange: (query: MyQuery) => void;
  onRunQuery: () => void;
}

const DATASETS = [
  { label: 'Weather & solar (POWER)', value: 'power' },
  { label: 'Natural events (EONET)', value: 'eonet' },
  { label: 'Global temperature (GISTEMP)', value: 'gistemp' },
];

// Common POWER parameters (community RE); any other POWER parameter code can be typed.
const POWER_PARAMETERS: Array<ComboboxOption<string>> = [
  { value: 'T2M', label: 'Temperature at 2 m', description: 'T2M · °C' },
  { value: 'T2M_MAX', label: 'Maximum temperature', description: 'T2M_MAX · °C' },
  { value: 'T2M_MIN', label: 'Minimum temperature', description: 'T2M_MIN · °C' },
  { value: 'PRECTOTCORR', label: 'Precipitation', description: 'PRECTOTCORR · mm/day' },
  { value: 'RH2M', label: 'Relative humidity', description: 'RH2M · %' },
  { value: 'WS2M', label: 'Wind speed at 2 m', description: 'WS2M · m/s' },
  { value: 'ALLSKY_SFC_SW_DWN', label: 'Solar irradiance', description: 'ALLSKY_SFC_SW_DWN · kWh/m²/day' },
  { value: 'CLRSKY_SFC_SW_DWN', label: 'Clear-sky solar irradiance', description: 'CLRSKY_SFC_SW_DWN · kWh/m²/day' },
  { value: 'PS', label: 'Surface pressure', description: 'PS · kPa' },
  { value: 'T2MDEW', label: 'Dew point', description: 'T2MDEW · °C' },
];

const EONET_CATEGORIES: Array<ComboboxOption<string>> = [
  ['wildfires', 'Wildfires'],
  ['severeStorms', 'Severe storms'],
  ['volcanoes', 'Volcanoes'],
  ['earthquakes', 'Earthquakes'],
  ['floods', 'Floods'],
  ['landslides', 'Landslides'],
  ['seaLakeIce', 'Sea and lake ice'],
  ['snow', 'Snow'],
  ['drought', 'Drought'],
  ['dustHaze', 'Dust and haze'],
  ['tempExtremes', 'Temperature extremes'],
  ['waterColor', 'Water color'],
  ['manmade', 'Manmade'],
].map(([value, label]) => ({ value, label }));

const STATUSES = [
  { label: 'All', value: 'all' },
  { label: 'Open', value: 'open' },
  { label: 'Closed', value: 'closed' },
];

const REGIONS = [
  { label: 'Global', value: 'GLB' },
  { label: 'Northern Hemisphere', value: 'NH' },
  { label: 'Southern Hemisphere', value: 'SH' },
];

const RESOLUTIONS = [
  { label: 'Monthly', value: 'monthly' },
  { label: 'Annual', value: 'annual' },
];

const list = (s?: string) =>
  (s ?? '')
    .split(',')
    .map((x) => x.trim())
    .filter(Boolean);

export function NasaEditor({ query, onChange, onRunQuery }: Props) {
  const params = query.params ?? {};
  const dataset = params.dataset || 'power';
  const update = (patch: Record<string, string>) => {
    onChange({ ...query, params: { ...params, ...patch } });
    onRunQuery();
  };
  const edit = (key: string) => (e: React.ChangeEvent<HTMLInputElement>) =>
    onChange({ ...query, params: { ...params, [key]: e.currentTarget.value } });

  return (
    <Stack direction="column" gap={0}>
      <InlineField label="Dataset" labelWidth={14}>
        <RadioButtonGroup options={DATASETS} value={dataset} onChange={(v) => update({ dataset: v })} />
      </InlineField>

      {dataset === 'power' && (
        <>
          <Stack gap={0}>
            <InlineField
              label="Latitude"
              labelWidth={14}
              tooltip="Decimal degrees, -90 to 90. Runs when the field loses focus."
            >
              <Input
                id="nasa-lat"
                width={14}
                value={params.lat ?? ''}
                placeholder="45.42"
                onChange={edit('lat')}
                onBlur={onRunQuery}
              />
            </InlineField>
            <InlineField label="Longitude" tooltip="Decimal degrees, -180 to 180">
              <Input
                id="nasa-lon"
                width={14}
                value={params.lon ?? ''}
                placeholder="-75.70"
                onChange={edit('lon')}
                onBlur={onRunQuery}
              />
            </InlineField>
          </Stack>
          <InlineField
            label="Parameters"
            labelWidth={14}
            grow
            tooltip="Daily values for ranges up to 3 years, monthly beyond that. Data starts in 1981; the newest days take about a week."
          >
            <MultiCombobox
              id="nasa-parameters"
              options={POWER_PARAMETERS}
              value={list(params.parameters || 'T2M')}
              createCustomValue
              width="auto"
              minWidth={30}
              maxWidth={100}
              onChange={(opts) => update({ parameters: opts.map((o) => o.value).join(',') })}
            />
          </InlineField>
        </>
      )}

      {dataset === 'eonet' && (
        <Stack gap={0}>
          <InlineField label="Categories" labelWidth={14} tooltip="Leave empty for every kind of event">
            <MultiCombobox
              id="nasa-categories"
              options={EONET_CATEGORIES}
              value={list(params.categories)}
              placeholder="All categories"
              width="auto"
              minWidth={30}
              maxWidth={80}
              onChange={(opts) => update({ categories: opts.map((o) => o.value).join(',') })}
            />
          </InlineField>
          <InlineField label="Status" tooltip="Open events are still active">
            <RadioButtonGroup
              options={STATUSES}
              value={params.status || 'all'}
              onChange={(v) => update({ status: v })}
            />
          </InlineField>
        </Stack>
      )}

      {dataset === 'gistemp' && (
        <Stack gap={0}>
          <InlineField label="Region" labelWidth={14}>
            <RadioButtonGroup
              options={REGIONS}
              value={params.region || 'GLB'}
              onChange={(v) => update({ region: v })}
            />
          </InlineField>
          <InlineField label="Resolution" tooltip="Annual is the calendar-year mean">
            <RadioButtonGroup
              options={RESOLUTIONS}
              value={params.resolution || 'monthly'}
              onChange={(v) => update({ resolution: v })}
            />
          </InlineField>
        </Stack>
      )}
    </Stack>
  );
}
