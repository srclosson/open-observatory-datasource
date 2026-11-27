import { DataSourceInstanceSettings, CoreApp, ScopedVars } from '@grafana/data';
import { DataSourceWithBackend, getTemplateSrv } from '@grafana/runtime';

import { MyQuery, MyDataSourceOptions, DEFAULT_QUERY } from './types';

// Params passed through untouched: the generic connector's YAML spec uses its
// own $__from/$__to macros, which Grafana's template service would replace.
// Other params use the csv format so a multi-value variable becomes "a,b"
// (e.g. several Data Commons places).
const RAW_PARAMS = new Set(['spec']);

export class DataSource extends DataSourceWithBackend<MyQuery, MyDataSourceOptions> {
  constructor(instanceSettings: DataSourceInstanceSettings<MyDataSourceOptions>) {
    super(instanceSettings);
  }

  getDefaultQuery(_: CoreApp): Partial<MyQuery> {
    return DEFAULT_QUERY;
  }

  applyTemplateVariables(query: MyQuery, scopedVars: ScopedVars): MyQuery {
    const templateSrv = getTemplateSrv();
    const params = Object.fromEntries(
      Object.entries(query.params ?? {}).map(([k, v]) => [
        k,
        RAW_PARAMS.has(k) ? v : templateSrv.replace(v, scopedVars, 'csv'),
      ])
    );
    return { ...query, params };
  }

  filterQuery(query: MyQuery): boolean {
    // Don't run a query until a connector is chosen.
    return !!query.connectorId;
  }
}
