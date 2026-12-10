import React, { useEffect, useRef, useState } from 'react';
import { css } from '@emotion/css';
import L from 'leaflet';
import 'leaflet/dist/leaflet.css';
import { GrafanaTheme2 } from '@grafana/data';
import { Button, Combobox, ComboboxOption, InlineField, Input, Stack, Text, useStyles2 } from '@grafana/ui';
import { DataSource } from '../datasource';
import { DcPlace, GeoPlace, placeLabel } from '../dataCommons';

export type { DcPlace, GeoPlace };

export interface LatLng {
  lat: number;
  lon: number;
}

const round = (n: number) => Math.round(n * 10000) / 10000; // ~11 m

/** Parses "45.42" style params; template variables and blanks are not points. */
export function pointOf(lat?: string, lon?: string): LatLng | undefined {
  const a = Number(lat);
  const b = Number(lon);
  if (!lat || !lon || !Number.isFinite(a) || !Number.isFinite(b) || Math.abs(a) > 90 || Math.abs(b) > 180) {
    return undefined;
  }
  return { lat: a, lon: b };
}

/**
 * Typeahead over addresses and place names. Each option's value is a key
 * into the latest results, so the caller gets the whole place back.
 */
export function usePlaceSearch(datasource: DataSource) {
  const found = useRef(new Map<string, GeoPlace>());
  const search = async (q: string): Promise<Array<ComboboxOption<string>>> => {
    if (q.trim().length < 2) {
      return [];
    }
    const places = await datasource.getResource<GeoPlace[]>('geocode', { q }, { showErrorAlert: false });
    return places.map((p) => {
      const key = `${p.lat},${p.lon},${p.label}`;
      found.current.set(key, p);
      return { value: key, label: p.label, description: p.kind };
    });
  };
  return { search, lookup: (key?: string) => (key ? found.current.get(key) : undefined) };
}

const getStyles = (theme: GrafanaTheme2) => ({
  map: css({
    height: 300,
    width: '100%',
    maxWidth: 720,
    marginBottom: theme.spacing(1),
    borderRadius: theme.shape.radius.default,
    border: `1px solid ${theme.colors.border.weak}`,
    // Grafana's dark theme would otherwise tint the attribution links.
    '.leaflet-control-attribution a': { color: '#0078a8' },
  }),
  pin: css({
    width: 16,
    height: 16,
    borderRadius: '50%',
    background: theme.colors.primary.main,
    border: '2px solid white',
    boxShadow: '0 0 3px rgba(0,0,0,0.6)',
  }),
});

/**
 * A small OpenStreetMap map: click or drag the pin to choose a point, scroll
 * or use the buttons to zoom. Shows the radius when one is given.
 */
export function PlaceMap({
  point,
  radiusKm,
  onPick,
}: {
  point?: LatLng;
  radiusKm?: number;
  onPick: (p: LatLng) => void;
}) {
  const styles = useStyles2(getStyles);
  const el = useRef<HTMLDivElement>(null);
  const map = useRef<L.Map | null>(null);
  const marker = useRef<L.Marker | null>(null);
  const circle = useRef<L.Circle | null>(null);
  const pick = useRef(onPick);
  useEffect(() => {
    pick.current = onPick;
  });

  useEffect(() => {
    if (!el.current) {
      return;
    }
    const m = L.map(el.current, { worldCopyJump: true }).setView([20, 0], 2);
    L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png', {
      maxZoom: 19,
      attribution: '&copy; <a href="https://www.openstreetmap.org/copyright" target="_blank">OpenStreetMap</a>',
    }).addTo(m);
    m.on('click', (e: L.LeafletMouseEvent) =>
      pick.current({ lat: round(e.latlng.lat), lon: round(e.latlng.wrap().lng) })
    );
    map.current = m;
    // The editor may lay out after mount; let Leaflet measure again.
    const t = setTimeout(() => m.invalidateSize(), 100);
    return () => {
      clearTimeout(t);
      m.remove();
      map.current = null;
      marker.current = null;
      circle.current = null;
    };
  }, []);

  const lat = point?.lat;
  const lon = point?.lon;
  useEffect(() => {
    const m = map.current;
    if (!m) {
      return;
    }
    marker.current?.remove();
    circle.current?.remove();
    marker.current = null;
    circle.current = null;
    if (lat === undefined || lon === undefined) {
      return;
    }
    const icon = L.divIcon({ className: '', html: `<div class="${styles.pin}"></div>`, iconSize: [16, 16] });
    const mk = L.marker([lat, lon], { icon, draggable: true, keyboard: false }).addTo(m);
    mk.on('dragend', () => {
      const p = mk.getLatLng().wrap();
      pick.current({ lat: round(p.lat), lon: round(p.lng) });
    });
    marker.current = mk;
    if (radiusKm && radiusKm > 0) {
      const c = L.circle([lat, lon], { radius: radiusKm * 1000, weight: 1, fillOpacity: 0.08, interactive: false });
      circle.current = c.addTo(m);
      m.fitBounds(c.getBounds(), { maxZoom: 13, animate: false });
    } else if (!m.getBounds().pad(-0.1).contains([lat, lon]) || m.getZoom() < 8) {
      m.setView([lat, lon], Math.max(m.getZoom(), 10), { animate: false });
    }
  }, [lat, lon, radiusKm, styles.pin]);

  return <div ref={el} className={styles.map} data-testid="place-map" />;
}

interface PickerProps {
  datasource: DataSource;
  params: Record<string, string>;
  /** Applies a params patch; run says whether to run the query too. */
  onPatch: (patch: Record<string, string>, run: boolean) => void;
  onRunQuery: () => void;
  prefix: string;
  label: string;
  tooltip: string;
  /** Draws the area queried around the point. */
  radiusKm?: string;
}

/**
 * Chooses the lat/lon params by searching an address or place, or on a map.
 * The raw coordinates stay editable (and accept dashboard variables).
 */
export function PlacePicker({
  datasource,
  params,
  onPatch,
  onRunQuery,
  prefix,
  label,
  tooltip,
  radiusKm,
}: PickerProps) {
  const { search, lookup } = usePlaceSearch(datasource);
  const point = pointOf(params.lat, params.lon);
  const [showMap, setShowMap] = useState(false);
  const setPoint = (p: LatLng, place: string) => onPatch({ lat: String(p.lat), lon: String(p.lon), place }, true);
  const current = params.place ? { value: params.place, label: params.place } : null;
  return (
    <Stack direction="column" gap={0}>
      <Stack gap={0} alignItems="flex-start" wrap="wrap">
        <InlineField
          label={label}
          labelWidth={14}
          tooltip={`${tooltip}. Search an address or place, or pick on the map.`}
        >
          <Combobox
            id={`${prefix}-place`}
            aria-label="Search address or place"
            options={search}
            value={current}
            placeholder={point ? 'Search to move the point' : 'Search an address or place'}
            width={40}
            isClearable
            onChange={(o) => {
              const p = lookup(o?.value);
              if (p) {
                setPoint({ lat: round(p.lat), lon: round(p.lon) }, p.label);
              } else if (!o) {
                onPatch({ place: '' }, false);
              }
            }}
          />
        </InlineField>
        <InlineField>
          <Input
            id={`${prefix}-lat`}
            aria-label="Latitude"
            width={12}
            value={params.lat ?? ''}
            placeholder="Latitude"
            onChange={(e) => onPatch({ lat: e.currentTarget.value, place: '' }, false)}
            onBlur={onRunQuery}
          />
        </InlineField>
        <InlineField>
          <Input
            id={`${prefix}-lon`}
            aria-label="Longitude"
            width={12}
            value={params.lon ?? ''}
            placeholder="Longitude"
            onChange={(e) => onPatch({ lon: e.currentTarget.value, place: '' }, false)}
            onBlur={onRunQuery}
          />
        </InlineField>
        <Button
          variant="secondary"
          fill="outline"
          icon="map-marker"
          aria-expanded={showMap}
          aria-controls={`${prefix}-map`}
          onClick={() => setShowMap(!showMap)}
        >
          {showMap ? 'Hide map' : 'Map'}
        </Button>
      </Stack>
      {showMap && (
        <div id={`${prefix}-map`}>
          <PlaceMap point={point} radiusKm={Number(radiusKm) || undefined} onPick={(p) => setPoint(p, '')} />
        </div>
      )}
    </Stack>
  );
}

function dcLabel(p: DcPlace, from?: GeoPlace): string {
  const name = placeLabel(p, from);
  return name === p.dcid ? name : `${name} (${p.dcid})`;
}

/**
 * Adds Data Commons places by searching a place or picking a point on the
 * map: shows the places that contain it (city, county, state, country) and
 * appends the one chosen to the places list.
 */
export function DataCommonsPlaceAdd({
  datasource,
  places,
  onAdd,
}: {
  datasource: DataSource;
  places: string;
  onAdd: (dcid: string) => void;
}) {
  const { search, lookup } = usePlaceSearch(datasource);
  const [showMap, setShowMap] = useState(false);
  const [point, setPoint] = useState<LatLng>();
  const [from, setFrom] = useState<GeoPlace>();
  const [found, setFound] = useState<DcPlace[]>();
  const [error, setError] = useState('');

  const resolve = async (p: LatLng, g?: GeoPlace) => {
    setPoint(p);
    setFrom(g);
    setFound(undefined);
    setError('');
    try {
      setFound(await datasource.getResource<DcPlace[]>('datacommons/places', p, { showErrorAlert: false }));
    } catch (e: unknown) {
      setError((e as { data?: { message?: string } })?.data?.message ?? 'lookup failed');
    }
  };
  const have = new Set(
    places
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)
  );
  return (
    <Stack direction="column" gap={0}>
      <Stack gap={0} alignItems="flex-start" wrap="wrap">
        <InlineField
          label="Add place"
          labelWidth={14}
          tooltip="Search an address or place, or pick a point on the map, then choose one of the places that contain it."
        >
          <Combobox
            id="datacommons-place-search"
            aria-label="Search address or place"
            options={search}
            value={from ? { value: from.label, label: from.label } : null}
            placeholder="Search an address or place"
            width={40}
            isClearable
            onChange={(o) => {
              const g = lookup(o?.value);
              if (g) {
                resolve({ lat: round(g.lat), lon: round(g.lon) }, g);
              } else {
                setFrom(undefined);
                setFound(undefined);
              }
            }}
          />
        </InlineField>
        <Button
          variant="secondary"
          fill="outline"
          icon="map-marker"
          aria-expanded={showMap}
          onClick={() => setShowMap(!showMap)}
        >
          {showMap ? 'Hide map' : 'Map'}
        </Button>
      </Stack>
      {showMap && <PlaceMap point={point} onPick={(p) => resolve(p)} />}
      {(found || error) && (
        <InlineField label="Contains it" labelWidth={14} tooltip="Click a place to add it to Places">
          <Stack gap={1} wrap="wrap" alignItems="center">
            {error && <Text color="error">{error}</Text>}
            {found?.length === 0 && <Text color="secondary">No Data Commons places here</Text>}
            {found?.map((p) => (
              <Button
                key={p.dcid}
                size="sm"
                variant="secondary"
                icon={have.has(p.dcid) ? 'check' : 'plus'}
                disabled={have.has(p.dcid)}
                tooltip={p.type}
                onClick={() => onAdd(p.dcid)}
              >
                {dcLabel(p, from)}
              </Button>
            ))}
          </Stack>
        </InlineField>
      )}
    </Stack>
  );
}
