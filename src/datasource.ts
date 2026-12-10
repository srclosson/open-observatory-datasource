import { DataSourceInstanceSettings, CoreApp, ScopedVars } from '@grafana/data';
import { DataSourceWithBackend, getTemplateSrv } from '@grafana/runtime';

import { MyQuery, MyDataSourceOptions, DEFAULT_QUERY, GENERIC_ID, CKAN_ID } from './types';
import { isRunnable } from './genericSpec';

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
    // The connector can come from a variable too, so one dashboard can serve
    // several sources (e.g. a station view linked from NWS and ECCC rows).
    const connectorId = query.connectorId ? templateSrv.replace(query.connectorId, scopedVars) : query.connectorId;
    return { ...query, connectorId, params };
  }

  filterQuery(query: MyQuery): boolean {
    // Don't run a query until a connector is chosen, and don't run the generic
    // connector until its form has a URL, time and value (or a legacy YAML spec).
    if (query.connectorId === CKAN_ID) {
      return isRunnable(query.spec);
    }
    if (query.connectorId === GENERIC_ID) {
      return isRunnable(query.spec) || Boolean(query.params?.spec);
    }
    return !!query.connectorId;
  }
}
