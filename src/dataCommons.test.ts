import { bestCandidate, breadcrumb, DcPlace, GeoPlace, placeLabel, placesFor, topicParam, WORLD } from './dataCommons';

const geo = (kind: string, extra: Partial<GeoPlace> = {}): GeoPlace => ({
  label: 'Washington, United States',
  name: 'Washington',
  country: 'United States',
  lat: 47.4,
  lon: -120.5,
  kind,
  ...extra,
});
const county: DcPlace = { dcid: 'geoId/53033', type: 'County' };
const state: DcPlace = { dcid: 'geoId/53', type: 'State' };
const usa: DcPlace = { dcid: 'country/USA', type: 'Country' };

describe('bestCandidate', () => {
  it('matches the geocoder kind to the Data Commons type', () => {
    expect(bestCandidate(geo('state'), [county, state, usa])).toEqual({ best: state, others: [county, usa] });
    expect(bestCandidate(geo('ADM1'), [county, state, usa]).best).toBe(state);
    expect(bestCandidate(geo('country'), [county, state, usa]).best).toBe(usa);
    expect(bestCandidate(geo('county'), [county, state, usa]).best).toBe(county);
  });
  it('falls back to the smallest (first) candidate', () => {
    expect(bestCandidate(geo('city'), [county, state, usa])).toEqual({ best: county, others: [state, usa] });
  });
  it('handles no candidates', () => {
    expect(bestCandidate(geo('city'), [])).toEqual({ best: undefined, others: [] });
  });
});

describe('placeLabel', () => {
  it('prefers the Data Commons name, then the geocoder, then the dcid', () => {
    expect(placeLabel({ ...state, name: 'Washington State' })).toBe('Washington State');
    expect(placeLabel(usa, geo('state'))).toBe('United States');
    expect(placeLabel({ dcid: 'wikidataId/Q1', type: 'Thing' })).toBe('wikidataId/Q1');
    expect(placeLabel({ dcid: WORLD.dcid, type: 'Place' })).toBe('World');
  });
});

describe('topic path', () => {
  it('round-trips', () => {
    expect(breadcrumb(topicParam(['dc/g/Economy', 'dc/g/Labor']))).toEqual(['dc/g/Economy', 'dc/g/Labor']);
    expect(breadcrumb('')).toEqual([]);
    expect(breadcrumb(undefined)).toEqual([]);
  });
});

describe('placesFor', () => {
  it('writes the tree choice as Advanced places', () => {
    expect(placesFor('Earth', 'Country')).toBe('Earth<-containedInPlace+{typeOf:Country}');
    expect(placesFor('country/CAN')).toBe('country/CAN');
    expect(placesFor('country/CAN', '')).toBe('country/CAN');
  });
});
