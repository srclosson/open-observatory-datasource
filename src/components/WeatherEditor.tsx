import React from 'react';
import { Combobox, ComboboxOption, InlineField, Input, MultiCombobox, RadioButtonGroup, Stack } from '@grafana/ui';
import { DataSource } from '../datasource';
import { MyQuery } from '../types';

interface Props {
  query: MyQuery;
  onChange: (query: MyQuery) => void;
  onRunQuery: () => void;
}

const DATASETS = [
  { label: 'Observations', value: 'observations' },
  { label: 'Alerts', value: 'alerts' },
];

// Shared variable keys; must match nws.Variables (ECCC has all but the last two).
const VARIABLES: Array<ComboboxOption<string>> = [
  { value: 'temperature', label: 'Temperature', description: '°C' },
  { value: 'dewpoint', label: 'Dew point', description: '°C' },
  { value: 'humidity', label: 'Relative humidity', description: '%' },
  { value: 'wind_speed', label: 'Wind speed', description: 'km/h' },
  { value: 'wind_gust', label: 'Wind gust', description: 'km/h' },
  { value: 'wind_direction', label: 'Wind direction', description: '°' },
  { value: 'pressure', label: 'Station pressure', description: 'hPa' },
  { value: 'mslp', label: 'Sea-level pressure', description: 'hPa' },
  { value: 'visibility', label: 'Visibility', description: 'km' },
  { value: 'precipitation', label: 'Precipitation (last hour)', description: 'mm' },
  { value: 'wind_chill', label: 'Wind chill', description: '°C' },
  { value: 'heat_index', label: 'Heat index', description: '°C' },
];
const ECCC_VARIABLES = VARIABLES.filter((v) => v.value !== 'wind_chill' && v.value !== 'heat_index');

const PROVINCES: Array<ComboboxOption<string>> = [
  ['', 'All of Canada'],
  ['AB', 'Alberta'],
  ['BC', 'British Columbia'],
  ['MB', 'Manitoba'],
  ['NB', 'New Brunswick'],
  ['NL', 'Newfoundland and Labrador'],
  ['NS', 'Nova Scotia'],
  ['NT', 'Northwest Territories'],
  ['NU', 'Nunavut'],
  ['ON', 'Ontario'],
  ['PE', 'Prince Edward Island'],
  ['QC', 'Quebec'],
  ['SK', 'Saskatchewan'],
  ['YT', 'Yukon'],
].map(([value, label]) => ({ value, label }));

const LANGS = [
  { label: 'English', value: 'en' },
  { label: 'Français', value: 'fr' },
];

const list = (s?: string) =>
  (s ?? '')
    .split(',')
    .map((x) => x.trim())
    .filter(Boolean);

function useParams({ query, onChange, onRunQuery }: Props) {
  const params = query.params ?? {};
  const update = (patch: Record<string, string>) => {
    onChange({ ...query, params: { ...params, ...patch } });
    onRunQuery();
  };
  const edit = (key: string) => (e: React.ChangeEvent<HTMLInputElement>) =>
    onChange({ ...query, params: { ...params, [key]: e.currentTarget.value } });
  return { params, update, edit };
}

/** Latitude/longitude pair; prefix keeps element ids unique per connector. */
function LatLon({ prefix, label, tooltip, ...props }: Props & { prefix: string; label: string; tooltip: string }) {
  const { params, edit } = useParams(props);
  return (
    <Stack gap={0}>
      <InlineField label={label} labelWidth={14} tooltip={tooltip}>
        <Input
          id={`${prefix}-lat`}
          aria-label="Latitude"
          width={14}
          value={params.lat ?? ''}
          placeholder="Latitude"
          onChange={edit('lat')}
          onBlur={props.onRunQuery}
        />
      </InlineField>
      <InlineField>
        <Input
          id={`${prefix}-lon`}
          aria-label="Longitude"
          width={14}
          value={params.lon ?? ''}
          placeholder="Longitude"
          onChange={edit('lon')}
          onBlur={props.onRunQuery}
        />
      </InlineField>
    </Stack>
  );
}

function Variables({ prefix, options, ...props }: Props & { prefix: string; options: Array<ComboboxOption<string>> }) {
  const { params, update } = useParams(props);
  return (
    <InlineField label="Variables" labelWidth={14} grow tooltip="One series per variable, in metric units">
      <MultiCombobox
        id={`${prefix}-variables`}
        options={options}
        value={list(params.variables || 'temperature')}
        width="auto"
        minWidth={30}
        maxWidth={100}
        onChange={(opts) => update({ variables: opts.map((o) => o.value).join(',') })}
      />
    </InlineField>
  );
}

/** US National Weather Service: observations by station id, active alerts by state or point. */
export function NwsEditor(props: Props) {
  const { params, update, edit } = useParams(props);
  const dataset = params.dataset || 'observations';
  return (
    <Stack direction="column" gap={0}>
      <InlineField label="Dataset" labelWidth={14}>
        <RadioButtonGroup options={DATASETS} value={dataset} onChange={(v) => update({ dataset: v })} />
      </InlineField>
      {dataset === 'observations' && (
        <>
          <InlineField
            label="Station"
            labelWidth={14}
            tooltip="An NWS/ICAO station id such as KNYC, KSEA or KORD. Leave empty to use the station nearest the latitude and longitude below. Keeps the last 7 days."
          >
            <Input
              id="nws-station"
              width={20}
              value={params.station ?? ''}
              placeholder="Nearest to lat/lon"
              onChange={edit('station')}
              onBlur={props.onRunQuery}
            />
          </InlineField>
          {!params.station && (
            <LatLon {...props} prefix="nws" label="Nearest to" tooltip="Decimal degrees, inside the United States" />
          )}
          <Variables {...props} prefix="nws" options={VARIABLES} />
        </>
      )}
      {dataset === 'alerts' && (
        <>
          <InlineField
            label="Area"
            labelWidth={14}
            tooltip="State or marine area codes, comma-separated (e.g. NY, WA, PZ). Leave empty to use the point below, or for every active alert."
          >
            <Input
              id="nws-area"
              width={20}
              value={params.area ?? ''}
              placeholder="All states"
              onChange={edit('area')}
              onBlur={props.onRunQuery}
            />
          </InlineField>
          {!params.area && (
            <LatLon {...props} prefix="nws" label="At point" tooltip="Alerts in effect at this location" />
          )}
        </>
      )}
    </Stack>
  );
}

/** Environment and Climate Change Canada: SWOB observations and public weather alerts. */
export function EcccEditor(props: Props & { datasource: DataSource }) {
  const { params, update } = useParams(props);
  const dataset = params.dataset || 'observations';
  const searchStations = (q: string) =>
    props.datasource.getResource<Array<ComboboxOption<string>>>('eccc/stations', { q }, { showErrorAlert: false });
  return (
    <Stack direction="column" gap={0}>
      <InlineField label="Dataset" labelWidth={14}>
        <RadioButtonGroup options={DATASETS} value={dataset} onChange={(v) => update({ dataset: v })} />
      </InlineField>
      {dataset === 'observations' && (
        <>
          <InlineField
            label="Station"
            labelWidth={14}
            grow
            tooltip="Search ~900 stations by name or ICAO code (e.g. Ottawa, CYYZ). Clear it to use the station nearest a latitude and longitude. Keeps the last 30 days."
          >
            <Combobox
              id="eccc-station"
              options={searchStations}
              value={params.station ? { value: params.station, label: params.stationName || params.station } : null}
              placeholder="Search stations, or nearest to lat/lon"
              isClearable
              createCustomValue
              onChange={(o) => update({ station: o?.value ?? '', stationName: o?.label ?? '' })}
            />
          </InlineField>
          {!params.station && (
            <LatLon {...props} prefix="eccc" label="Nearest to" tooltip="Decimal degrees, inside Canada" />
          )}
          <Variables {...props} prefix="eccc" options={ECCC_VARIABLES} />
        </>
      )}
      {dataset === 'alerts' && (
        <>
          <Stack gap={0}>
            <InlineField label="Province" labelWidth={14}>
              <Combobox
                id="eccc-province"
                options={PROVINCES}
                value={params.province ?? ''}
                width={30}
                onChange={(o) => update({ province: o.value })}
              />
            </InlineField>
            <InlineField label="Language">
              <RadioButtonGroup options={LANGS} value={params.lang || 'en'} onChange={(v) => update({ lang: v })} />
            </InlineField>
          </Stack>
          <LatLon
            {...props}
            prefix="eccc"
            label="At point"
            tooltip="Optional: only alerts whose region covers this location"
          />
        </>
      )}
    </Stack>
  );
}
