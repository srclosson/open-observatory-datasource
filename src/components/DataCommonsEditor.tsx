import React, { useEffect, useRef, useState } from 'react';
import { PanelData } from '@grafana/data';
import { Button, Checkbox, Combobox, ComboboxOption, InlineField, Input, Stack, Text } from '@grafana/ui';
import { DataSource } from '../datasource';
import { MyQuery } from '../types';
import { bestCandidate, breadcrumb, DcPlace, GeoPlace, placeLabel, placesFor, topicParam, WORLD } from '../dataCommons';
import { DataCommonsPlaceAdd, LatLng, PlaceMap, usePlaceSearch } from './PlacePicker';

interface Props {
  query: MyQuery;
  onChange: (query: MyQuery) => void;
  onRunQuery: () => void;
  datasource: DataSource;
  data?: PanelData;
}

/** pkg/connectors/datacommons TopicNode / TopicLevel / ChildType. */
interface TopicNode {
  id: string;
  name: string;
  count: number; // -1 = unknown
}
interface TopicLevel {
  id: string;
  name: string;
  groups: TopicNode[];
  measures: TopicNode[];
  filtered: boolean;
}
interface ChildType {
  value: string;
  label: string;
  count: number;
}

const MAX_MEASURES = 5;
const NAME_SEP = '|'; // variable_names: display names can contain commas
const NO_KEY = 'Add your Data Commons key in the datasource settings to run queries.';

// Popular Data Commons statistical variables, for the Advanced view; any DCID can be typed in.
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

const split = (s: string | undefined, sep: string) =>
  (s ?? '')
    .split(sep)
    .map((x) => x.trim())
    .filter(Boolean);

const message = (e: unknown, fallback: string) =>
  (e as { data?: { message?: string } })?.data?.message || (e as Error)?.message || fallback;

/** Data Commons: browse by place (Where) and topic tree (What), or edit raw DCIDs (Advanced). */
export function DataCommonsEditor({ query, onChange, onRunQuery, datasource, data }: Props) {
  const params = query.params ?? {};
  // Patches merge into the newest query, not the one captured when an async
  // lookup started, so a slow answer never undoes edits made meanwhile.
  const latest = useRef(query);
  useEffect(() => {
    latest.current = query;
  }, [query]);
  const set = (patch: Record<string, string>, run = true) => {
    const q = latest.current;
    const next = { ...q, params: { ...(q.params ?? {}), ...patch } };
    latest.current = next;
    onChange(next);
    if (run) {
      onRunQuery();
    }
  };
  const [advanced, setAdvanced] = useState(Boolean(params.places) && !params.place);
  const toggleAdvanced = () => {
    if (!advanced && params.place) {
      // Show the tree's choice as raw places, so editing here keeps meaning the same thing.
      set({ places: placesFor(params.place, params.each) }, false);
    }
    setAdvanced(!advanced);
  };
  const noKey = (data?.errors ?? []).some((e) => /Data Commons key|apikeys\.datacommons\.org/.test(e.message ?? ''));

  return (
    <Stack direction="column" gap={0}>
      {noKey && (
        <Text color="warning" element="p">
          {NO_KEY}
        </Text>
      )}
      {advanced ? (
        <Advanced params={params} set={set} onChange={onChange} query={query} datasource={datasource} />
      ) : (
        <>
          <Where params={params} set={set} datasource={datasource} />
          <What params={params} set={set} datasource={datasource} />
        </>
      )}
      <Stack gap={1}>
        <Button size="sm" variant="secondary" fill="text" icon={advanced ? 'sitemap' : 'pen'} onClick={toggleAdvanced}>
          {advanced ? 'Browse' : 'Advanced'}
        </Button>
      </Stack>
    </Stack>
  );
}

interface PartProps {
  params: Record<string, string>;
  set: (patch: Record<string, string>, run?: boolean) => void;
  datasource: DataSource;
}

/** Where: a place (search, map or World) and an optional breakdown into its child places. */
function Where({ params, set, datasource }: PartProps) {
  const { search, lookup } = usePlaceSearch(datasource);
  const [types, setTypes] = useState<ChildType[]>();
  const [others, setOthers] = useState<DcPlace[]>([]);
  const [from, setFrom] = useState<GeoPlace>();
  const [showMap, setShowMap] = useState(false);
  const [error, setError] = useState('');
  const lookups = useRef(0); // only the newest place lookup may land
  const place = params.place || WORLD.dcid;

  useEffect(() => {
    let live = true;
    datasource
      .getResource<ChildType[]>('datacommons/childtypes', { place }, { showErrorAlert: false })
      .then((t) => live && setTypes(t))
      .catch(() => live && setTypes([]));
    return () => {
      live = false;
    };
  }, [datasource, place]);

  const choose = (p: DcPlace, geo?: GeoPlace, rest: DcPlace[] = []) => {
    lookups.current++; // a pick supersedes any lookup still in flight
    setOthers(rest);
    setFrom(geo);
    // The breakdown may not exist inside the new place; childtypes reloads and the dropdown shows what does.
    // Picking a Where replaces any Advanced places list.
    set({
      place: p.dcid,
      place_name: placeLabel(p, geo),
      each: p.dcid === params.place ? (params.each ?? '') : '',
      places: '',
    });
  };

  const resolve = async (point: LatLng, geo?: GeoPlace) => {
    const mine = ++lookups.current;
    setError('');
    try {
      const found = await datasource.getResource<DcPlace[]>('datacommons/places', point, { showErrorAlert: false });
      if (mine !== lookups.current) {
        return; // a newer pick or lookup won
      }
      const { best, others: rest } = bestCandidate(
        geo ?? { label: '', name: '', lat: point.lat, lon: point.lon },
        found
      );
      if (best) {
        choose(best, geo, rest);
      } else {
        setError('No Data Commons place there');
      }
    } catch (e) {
      if (mine === lookups.current) {
        setError(message(e, 'Place lookup failed'));
      }
    }
  };

  const options = async (q: string): Promise<Array<ComboboxOption<string>>> => {
    const world = { value: WORLD.dcid, label: WORLD.name, description: 'Everywhere' };
    if (q.trim().length < 2) {
      return [world];
    }
    const found = await search(q);
    return 'world'.startsWith(q.trim().toLowerCase()) ? [world, ...found] : found;
  };

  const eachOptions: Array<ComboboxOption<string>> = [
    { value: '', label: '— (the place itself)' },
    ...(types ?? []).map((t) => ({ value: t.value, label: `${t.label} (${t.count})` })),
  ];
  if (params.each && !eachOptions.some((o) => o.value === params.each)) {
    eachOptions.push({ value: params.each, label: params.each });
  }

  return (
    <Stack direction="column" gap={0}>
      <Stack gap={0} alignItems="flex-start" wrap="wrap">
        <InlineField
          label="Where"
          labelWidth={14}
          tooltip="Search a place or address, pick World, or choose a point on the map"
        >
          <Combobox
            id="datacommons-where"
            aria-label="Where"
            options={options}
            value={
              params.place
                ? { value: place, label: params.place_name || (place === WORLD.dcid ? WORLD.name : place) }
                : null
            }
            placeholder={
              params.places ? `Using Advanced places: ${params.places}` : 'Pick a place (now: United States)'
            }
            width={36}
            onChange={(o) => {
              if (o?.value === WORLD.dcid) {
                choose({ dcid: WORLD.dcid, type: 'Place', name: WORLD.name });
                return;
              }
              const geo = lookup(o?.value);
              if (geo) {
                resolve({ lat: geo.lat, lon: geo.lon }, geo);
              }
            }}
          />
        </InlineField>
        <InlineField label="each" tooltip="Break the place into every place of this kind inside it">
          <Combobox
            id="datacommons-each"
            aria-label="each"
            options={eachOptions}
            value={params.each ?? ''}
            width={26}
            // A breakdown needs a place; with none chosen yet it applies to the World shown.
            onChange={(o) =>
              set(
                params.place
                  ? { each: o?.value ?? '' }
                  : { each: o?.value ?? '', place: WORLD.dcid, place_name: WORLD.name, places: '' }
              )
            }
          />
        </InlineField>
        <Button variant="secondary" fill="outline" icon="map-marker" onClick={() => setShowMap(!showMap)}>
          {showMap ? 'Hide map' : 'Map'}
        </Button>
      </Stack>
      {showMap && <PlaceMap onPick={(p) => resolve(p)} />}
      {(others.length > 0 || error) && (
        <InlineField label="also" labelWidth={14} tooltip="Other Data Commons places at that spot">
          <Stack gap={1} wrap="wrap" alignItems="center">
            {error && <Text color="error">{error}</Text>}
            {others.map((p) => (
              <Button
                key={p.dcid}
                size="sm"
                variant="secondary"
                fill="outline"
                tooltip={p.type}
                onClick={() =>
                  choose(
                    p,
                    from,
                    others.filter((x) => x !== p)
                  )
                }
              >
                {placeLabel(p, from)}
              </Button>
            ))}
          </Stack>
        </InlineField>
      )}
      {params.each && (
        <Text color="secondary" variant="bodySmall" element="p">
          Tip: Bar chart, Table or Geomap show one value per place better than a time series.
        </Text>
      )}
    </Stack>
  );
}

/** What: drill down the topic tree to measures; tick up to five. */
function What({ params, set, datasource }: PartProps) {
  const path = breadcrumb(params.topic);
  const group = path[path.length - 1] ?? '';
  const [attempt, setAttempt] = useState(0);
  const [crumbs, setCrumbs] = useState<Record<string, string>>({});
  const [canSearch, setCanSearch] = useState(true);
  const chosen = split(params.variable, ',');
  const chosenNames = split(params.variable_names, NAME_SEP);
  const nameOf = (id: string) => chosenNames[chosen.indexOf(id)] || id;

  // The answer is kept with the request it belongs to, so a stale one never shows.
  const want = [group, params.place ?? '', params.each ?? '', attempt].join('\n');
  const [loaded, setLoaded] = useState<{ key: string; level?: TopicLevel; error?: string }>({ key: '' });
  useEffect(() => {
    let live = true;
    datasource
      .getResource<TopicLevel>(
        'datacommons/topic',
        { group, place: params.place ?? '', each: params.each ?? '' },
        { showErrorAlert: false }
      )
      .then((l) => {
        if (live) {
          setLoaded({ key: want, level: l });
          setCrumbs((c) => ({ ...c, [l.id]: l.name }));
        }
      })
      .catch((e) => live && setLoaded({ key: want, error: message(e, 'Could not load topics') }));
    return () => {
      live = false;
    };
  }, [datasource, group, params.place, params.each, want]);
  const level = loaded.key === want ? loaded.level : undefined;
  const error = loaded.key === want ? (loaded.error ?? '') : '';

  const goTo = (p: string[]) => set({ topic: topicParam(p) }, false);
  const toggle = (m: TopicNode, on: boolean) => {
    const ids = on ? [...chosen, m.id] : chosen.filter((id) => id !== m.id);
    const names = ids.map((id) => (id === m.id ? m.name : nameOf(id)));
    set({ variable: ids.join(','), variable_names: names.join(NAME_SEP), topic: topicParam(path) });
  };
  const full = chosen.length >= MAX_MEASURES;

  const searchMeasures = async (q: string): Promise<Array<ComboboxOption<string>>> => {
    try {
      const found = await datasource.getResource<TopicNode[]>(
        'datacommons/search',
        { q, place: params.place ?? '', each: params.each ?? '' },
        { showErrorAlert: false }
      );
      return found.map((m) => ({ value: m.id, label: m.name }));
    } catch {
      setCanSearch(false);
      return [];
    }
  };

  const placeName = params.place_name || WORLD.name;
  return (
    <Stack direction="column" gap={0}>
      <Stack gap={0} alignItems="center" wrap="wrap">
        <InlineField label="What" labelWidth={14} tooltip="Open a topic to narrow down, then tick a measure">
          <Stack gap={0.5} alignItems="center" wrap="wrap">
            <Button size="sm" variant="secondary" fill="text" onClick={() => goTo([])}>
              Data Commons
            </Button>
            {path.map((id, i) => (
              <React.Fragment key={id}>
                <Text color="secondary">›</Text>
                <Button size="sm" variant="secondary" fill="text" onClick={() => goTo(path.slice(0, i + 1))}>
                  {crumbs[id] || id.replace(/^dc\/g\//, '')}
                </Button>
              </React.Fragment>
            ))}
          </Stack>
        </InlineField>
        {canSearch && (
          <InlineField>
            <Combobox
              id="datacommons-find-measure"
              aria-label="Find a measure"
              placeholder="find a measure…"
              options={searchMeasures}
              value={null}
              width={30}
              disabled={full}
              onChange={(o) =>
                o && !chosen.includes(o.value) && toggle({ id: o.value, name: o.label ?? o.value, count: 0 }, true)
              }
            />
          </InlineField>
        )}
      </Stack>
      <div style={{ marginLeft: 112, maxHeight: 260, overflowY: 'auto' }}>
        {error && (
          <Stack gap={1} alignItems="center">
            <Text color="error">{error}</Text>
            <Button size="sm" variant="secondary" onClick={() => setAttempt(attempt + 1)}>
              Retry
            </Button>
          </Stack>
        )}
        {!level && !error && <Text color="secondary">Loading topics…</Text>}
        {level && level.groups.length === 0 && level.measures.length === 0 && (
          <Text color="secondary">No data here for {placeName}</Text>
        )}
        {level && (
          <Stack direction="column" gap={0.5}>
            <Stack gap={1} wrap="wrap">
              {level.groups.map((g) => (
                <Button
                  key={g.id}
                  size="sm"
                  variant="secondary"
                  icon="angle-right"
                  onClick={() => {
                    setCrumbs((c) => ({ ...c, [g.id]: g.name }));
                    goTo([...path, g.id]);
                  }}
                >
                  {g.count >= 0 ? `${g.name} (${g.count})` : g.name}
                </Button>
              ))}
            </Stack>
            {level.measures.map((m) => {
              const on = chosen.includes(m.id);
              return (
                <div key={m.id} title={!on && full ? 'Up to 5 measures' : m.id}>
                  <Checkbox
                    label={m.name}
                    value={on}
                    disabled={!on && full}
                    onChange={(e) => toggle(m, e.currentTarget.checked)}
                  />
                </div>
              );
            })}
          </Stack>
        )}
      </div>
      {chosen.length > 0 && (
        <InlineField label="Chosen" labelWidth={14}>
          <Stack gap={1} wrap="wrap" alignItems="center">
            {chosen.map((id) => (
              <Button
                key={id}
                size="sm"
                variant="primary"
                fill="outline"
                icon="times"
                tooltip={id}
                onClick={() => toggle({ id, name: nameOf(id), count: 0 }, false)}
              >
                {nameOf(id)}
              </Button>
            ))}
          </Stack>
        </InlineField>
      )}
    </Stack>
  );
}

/** Advanced: raw DCIDs and expressions, as before the tree. */
function Advanced({
  params,
  set,
  datasource,
  onChange,
  query,
}: PartProps & { onChange: (q: MyQuery) => void; query: MyQuery }) {
  const raw = (patch: Record<string, string>) => ({ ...patch, place: '', place_name: '', each: '' });
  return (
    <Stack direction="column" gap={0}>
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
          onChange={(v) => set(raw({ variable: v.value, variable_names: '' }))}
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
          onChange={(e) => onChange({ ...query, params: { ...params, ...raw({ places: e.currentTarget.value }) } })}
          onBlur={() => set({}, true)}
        />
      </InlineField>
      <DataCommonsPlaceAdd
        datasource={datasource}
        places={params.places ?? ''}
        onAdd={(dcid) => {
          const current = (params.places ?? '').trim();
          set(raw({ places: current ? `${current}, ${dcid}` : dcid }));
        }}
      />
    </Stack>
  );
}
