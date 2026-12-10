// Pure helpers for the Data Commons editor (no React, no Leaflet).

/** A geocoder result (pkg/geocode Place). */
export interface GeoPlace {
  label: string;
  name: string;
  city?: string;
  county?: string;
  state?: string;
  country?: string;
  lat: number;
  lon: number;
  kind?: string;
}

/** A Data Commons place containing a point (pkg/connectors/datacommons Place). */
export interface DcPlace {
  dcid: string;
  type: string;
  name?: string;
}

export const WORLD = { dcid: 'Earth', name: 'World' };

const COUNTRY = ['Country'];
const STATE = ['State', 'AdministrativeArea1'];
const COUNTY = ['County', 'AdministrativeArea2'];
const CITY = ['City', 'Town', 'Village'];

/** Data Commons types that fit a geocoder kind (Photon type or GeoNames code). */
function wantedTypes(kind = ''): string[] {
  const k = kind.toLowerCase();
  if (k === 'country' || k.startsWith('pcl')) {
    return COUNTRY;
  }
  if (k === 'state' || k === 'adm1') {
    return STATE;
  }
  if (k === 'county' || k === 'adm2') {
    return COUNTY;
  }
  return CITY;
}

/**
 * Picks the Data Commons place a search result means: the candidate whose
 * type fits the result's kind, else the smallest (Data Commons lists the
 * smallest first). The rest are offered as alternatives.
 */
export function bestCandidate(geo: GeoPlace, candidates: DcPlace[]): { best?: DcPlace; others: DcPlace[] } {
  if (candidates.length === 0) {
    return { best: undefined, others: [] };
  }
  const wanted = wantedTypes(geo.kind);
  const best = candidates.find((c) => wanted.includes(c.type)) ?? candidates[0];
  return { best, others: candidates.filter((c) => c !== best) };
}

/** Display name: Data Commons' own, else from the geocoder by type, else the DCID. */
export function placeLabel(p: DcPlace, geo?: GeoPlace): string {
  if (p.name) {
    return p.name;
  }
  if (p.dcid === WORLD.dcid) {
    return WORLD.name;
  }
  let fromGeo: string | undefined;
  if (COUNTRY.includes(p.type)) {
    fromGeo = geo?.country;
  } else if (STATE.includes(p.type)) {
    fromGeo = geo?.state;
  } else if (COUNTY.includes(p.type)) {
    fromGeo = geo?.county;
  } else if (CITY.includes(p.type)) {
    fromGeo = geo?.city || geo?.name;
  }
  return fromGeo || p.dcid;
}

const SEP = '|';

/** The stored `topic` param: the path of group DCIDs from the root. */
export function topicParam(path: string[]): string {
  return path.join(SEP);
}

export function breadcrumb(topic?: string): string[] {
  return (topic ?? '').split(SEP).filter(Boolean);
}

/** The Advanced "Places" value equivalent to a tree Where (+ each); mirrors entitiesFor in the backend. */
export function placesFor(place: string, each?: string): string {
  return each ? `${place}<-containedInPlace+{typeOf:${each}}` : place;
}
