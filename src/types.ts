import { DataSourceJsonData } from '@grafana/data';
import { DataQuery } from '@grafana/schema';

export const USGS_ID = 'usgs-earthquakes';
export const GENERIC_ID = 'generic';
export const DATACOMMONS_ID = 'datacommons';
export const STATCAN_ID = 'statcan';
export const BOC_ID = 'bankofcanada';
export const CKAN_ID = 'ckan';
export const WORLDBANK_ID = 'worldbank';
export const NASA_ID = 'nasa';
export const NWS_ID = 'nws';
export const ECCC_ID = 'eccc';
export const WEATHER_ID = 'weather';
export const CWOP_ID = 'cwop';

/** Query model; mirrors queryModel in pkg/plugin/datasource.go. */
export interface MyQuery extends DataQuery {
  connectorId?: string;
  params?: Record<string, string>;
  /** Generic connector spec, built by the form in GenericEditor. */
  spec?: GenericSpec;
}

/** Mirrors declarative.Spec's JSON form (pkg/connectors/declarative/spec.go). */
export interface GenericSpec {
  name?: string;
  baseUrl?: string;
  request?: { method?: string; path?: string; params?: Record<string, string>; headers?: Record<string, string> };
  response?: {
    format?: string;
    list?: string;
    timestamp?: { path?: string; format?: string };
    value?: { path?: string };
    labels?: Record<string, { path: string }>;
  };
}

/** Response of POST resources/generic/sample (declarative.Detection). */
export interface Detection {
  format: string;
  candidates: Candidate[];
}

export interface Candidate {
  list: string;
  label: string;
  rows: number;
  fields: DetectedField[];
  time?: string;
  timeFormat?: string;
  value?: string;
  /** Suggested split-by fields (when timestamps repeat). */
  labels?: string[];
  preview: Array<Record<string, string>>;
}

export interface DetectedField {
  path: string;
  kind: 'time' | 'number' | 'string' | 'bool' | 'empty';
  timeFormat?: string;
  example?: string;
  /** Why a guess is doubtful, e.g. ambiguous day/month order. */
  note?: string;
  /** Named like time, but no format reads its values. */
  maybeTime?: boolean;
  /** Share of sampled values each time format reads ('auto' = no format). */
  formats?: Record<string, number>;
  /** A sampled value each partly-fitting format can't read. */
  misses?: Record<string, string>;
}

export const DEFAULT_QUERY: Partial<MyQuery> = {
  connectorId: USGS_ID,
  params: { magnitude: '2.5' },
};

/**
 * These are options configured for each DataSource instance
 */
export interface MyDataSourceOptions extends DataSourceJsonData {}

/**
 * Value that is used in the backend, but never sent over HTTP to the frontend
 */
export interface MySecureJsonData {
  apiKey?: string;
  /** Google Data Commons key (apikeys.datacommons.org); read by pkg/connectors/datacommons. */
  dataCommonsApiKey?: string;
}

/** Response of GET resources/statcan/table (statcan.Table). */
export interface StatCanTable {
  productId: string;
  number: string;
  title: string;
  frequency?: string;
  start: string;
  end: string;
  dimensions: Array<{ position: number; name: string; members: Array<{ id: number; name: string; parent?: string }> }>;
}

/** Entry of GET resources/ckan/datasets (ckan.Dataset). */
export interface CkanDataset {
  id: string;
  title: string;
  organization?: string;
  resources: CkanResource[];
}

export interface CkanResource {
  id: string;
  name: string;
  format: string;
  url: string;
  datastore: boolean;
}
