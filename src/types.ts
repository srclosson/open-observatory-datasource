import { DataSourceJsonData } from '@grafana/data';
import { DataQuery } from '@grafana/schema';

export const USGS_ID = 'usgs-earthquakes';
export const GENERIC_ID = 'generic';

/** Query model; mirrors queryModel in pkg/plugin/datasource.go. */
export interface MyQuery extends DataQuery {
  connectorId?: string;
  params?: Record<string, string>;
}

export const DEFAULT_QUERY: Partial<MyQuery> = {
  connectorId: USGS_ID,
  params: { magnitude: '2.5' },
};

/**
 * These are options configured for each DataSource instance
 */
export interface MyDataSourceOptions extends DataSourceJsonData {
  path?: string;
}

/**
 * Value that is used in the backend, but never sent over HTTP to the frontend
 */
export interface MySecureJsonData {
  apiKey?: string;
}
