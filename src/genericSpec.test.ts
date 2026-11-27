import { applyCandidate, errorMessage, isRunnable, joinUrl, labelName, splitUrl } from './genericSpec';
import { Candidate } from './types';

describe('splitUrl / joinUrl', () => {
  it('keeps macros in the path and round-trips', () => {
    const url = 'https://api.example.org/v1/data?start=$__from:yyyy-MM-dd&key=${apiKey}';
    const parts = splitUrl(url);
    expect(parts).toEqual({
      baseUrl: 'https://api.example.org',
      path: '/v1/data?start=$__from:yyyy-MM-dd&key=${apiKey}',
    });
    expect(joinUrl({ baseUrl: parts.baseUrl, request: { path: parts.path } })).toBe(url);
  });

  it('handles a bare host', () => {
    expect(splitUrl(' https://example.org ')).toEqual({ baseUrl: 'https://example.org', path: '' });
  });
});

describe('applyCandidate', () => {
  const c: Candidate = {
    list: 'items[*]',
    label: 'items (records)',
    rows: 2,
    fields: [],
    time: 'timestamp',
    timeFormat: 'yyyyMMddHH',
    value: 'views',
    preview: [],
  };

  it('sets list, time and value and clears labels', () => {
    const spec = applyCandidate(
      { baseUrl: 'https://x.org', response: { format: 'json', labels: { a: { path: 'a' } } } },
      c
    );
    expect(spec.response).toEqual({
      format: 'json',
      list: 'items[*]',
      timestamp: { path: 'timestamp', format: 'yyyyMMddHH' },
      value: { path: 'views' },
      labels: undefined,
    });
    expect(isRunnable(spec)).toBe(true);
  });

  it('applies suggested split-by fields as labels', () => {
    expect(applyCandidate({}, { ...c, labels: ['meta.source'] }).response?.labels).toEqual({
      source: { path: 'meta.source' },
    });
  });

  it('drops the list for parallel arrays', () => {
    expect(applyCandidate({}, { ...c, list: '' }).response?.list).toBeUndefined();
  });
});

it('labelName uses the last path segment', () => {
  expect(labelName('meta.region')).toBe('region');
  expect(labelName('daily.city[*]')).toBe('city');
  expect(labelName('[2]')).toBe('[2]');
});

it('errorMessage prefers the backend message', () => {
  expect(errorMessage({ data: { message: 'HTTP 404' }, message: 'Bad Request' })).toBe('HTTP 404');
  expect(errorMessage(new Error('boom'))).toBe('boom');
});
