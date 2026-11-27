import { Candidate, GenericSpec } from './types';

/**
 * Splits a full URL into the spec's baseUrl (scheme + host) and path (the
 * rest, with $__from / ${apiKey} macros left intact; the backend only
 * expands macros in the path).
 */
export function splitUrl(url: string): { baseUrl: string; path: string } {
  const trimmed = url.trim();
  const m = trimmed.match(/^(https?:\/\/[^/?#]+)(.*)$/i);
  return m ? { baseUrl: m[1], path: m[2] } : { baseUrl: trimmed, path: '' };
}

export function joinUrl(spec?: GenericSpec): string {
  return (spec?.baseUrl ?? '') + (spec?.request?.path ?? '');
}

/** Label name for a field path: its last segment, e.g. "meta.region" -> "region". */
export function labelName(path: string): string {
  return (
    path
      .replace(/\[[^\]]*\]$/, '')
      .split('.')
      .pop() || path
  );
}

/** Points the spec at a detected row set, using its suggested time, value and split-by fields. */
export function applyCandidate(spec: GenericSpec, c: Candidate): GenericSpec {
  return {
    ...spec,
    response: {
      ...spec.response,
      list: c.list || undefined,
      timestamp: c.time ? { path: c.time, format: c.timeFormat } : undefined,
      value: c.value ? { path: c.value } : undefined,
      labels: c.labels?.length ? Object.fromEntries(c.labels.map((p) => [labelName(p), { path: p }])) : undefined,
    },
  };
}

/** True when the spec has everything the backend needs to run it. */
export function isRunnable(spec?: GenericSpec): boolean {
  return Boolean(spec?.baseUrl && spec.response?.timestamp?.path && spec.response?.value?.path);
}

/** Message from a failed postResource call (Grafana puts our body in `data`). */
export function errorMessage(e: unknown): string {
  const err = e as { data?: { message?: string }; message?: string };
  return err?.data?.message ?? err?.message ?? String(e);
}
