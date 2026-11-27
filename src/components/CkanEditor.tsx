import React, { useState } from 'react';
import { TimeRange } from '@grafana/data';
import { Combobox, ComboboxOption, InlineField, Stack } from '@grafana/ui';
import { DataSource } from '../datasource';
import { joinUrl, splitUrl } from '../genericSpec';
import { CkanDataset, CkanResource, MyQuery } from '../types';
import { GenericEditor } from './GenericEditor';

interface Props {
  query: MyQuery;
  onChange: (query: MyQuery) => void;
  onRunQuery: () => void;
  datasource: DataSource;
  range?: TimeRange;
}

/** CKAN catalogs; any other CKAN site (e.g. https://catalog.data.gov) can be typed in. */
export const PORTALS: Array<ComboboxOption<string>> = [
  { label: 'Government of Canada', value: 'https://open.canada.ca/data', description: 'open.canada.ca' },
  { label: 'Alberta', value: 'https://open.alberta.ca', description: 'open.alberta.ca' },
  { label: 'British Columbia', value: 'https://catalogue.data.gov.bc.ca', description: 'catalogue.data.gov.bc.ca' },
  { label: 'Ontario', value: 'https://data.ontario.ca', description: 'data.ontario.ca' },
  { label: 'Québec', value: 'https://www.donneesquebec.ca/recherche', description: 'donneesquebec.ca' },
  { label: 'Toronto', value: 'https://ckan0.cf.opendata.inter.prod-toronto.ca', description: 'open.toronto.ca' },
  { label: 'Montréal', value: 'https://donnees.montreal.ca', description: 'donnees.montreal.ca' },
];

function resourceOption(r: CkanResource): ComboboxOption<string> {
  return {
    value: r.id,
    label: r.name,
    description: r.datastore ? `${r.format || 'table'} · queryable` : r.format,
  };
}

export function CkanEditor({ query, onChange, onRunQuery, datasource, range }: Props) {
  const params = query.params ?? {};
  const portal = params.portal || PORTALS[0].value;
  // Search results by id, so picking a dataset can list its files.
  const [seen, setSeen] = useState<Record<string, CkanDataset>>({});
  const dataset = params.dataset ? seen[params.dataset] : undefined;

  const searchDatasets = async (q: string): Promise<Array<ComboboxOption<string>>> => {
    const found = await datasource.getResource<CkanDataset[]>(
      'ckan/datasets',
      { portal, q },
      { showErrorAlert: false }
    );
    setSeen((prev) => ({ ...prev, ...Object.fromEntries(found.map((d) => [d.id, d])) }));
    return found.map((d) => ({
      value: d.id,
      label: d.title,
      description: [d.organization, `${d.resources.length} file${d.resources.length === 1 ? '' : 's'}`]
        .filter(Boolean)
        .join(' · '),
    }));
  };

  const pick = (d: CkanDataset, r: CkanResource) => {
    const { baseUrl, path } = splitUrl(r.url);
    onChange({
      ...query,
      params: { portal, dataset: d.id, datasetTitle: d.title, resource: r.id, resourceName: r.name },
      spec: {
        name: d.title,
        baseUrl,
        request: { path },
        response: { format: r.format === 'CSV' && !r.datastore ? 'csv' : 'json' },
      },
    });
  };

  const resourceOptions = dataset
    ? dataset.resources.map(resourceOption)
    : params.resource
      ? [{ value: params.resource, label: params.resourceName || params.resource }]
      : [];

  return (
    <Stack direction="column" gap={0}>
      <InlineField
        label="Catalog"
        labelWidth={14}
        tooltip="A CKAN open-data catalog. Pick one, or type the URL of any other CKAN site."
      >
        <Combobox
          id="ckan-portal"
          options={PORTALS}
          value={portal}
          createCustomValue
          width={40}
          onChange={(o) => onChange({ ...query, params: { portal: o.value }, spec: undefined })}
        />
      </InlineField>
      <InlineField
        label="Dataset"
        labelWidth={14}
        grow
        tooltip="Search the catalog; only datasets with CSV or JSON files are listed."
      >
        <Combobox
          key={portal}
          id="ckan-dataset"
          options={searchDatasets}
          value={params.dataset ? { value: params.dataset, label: params.datasetTitle || params.dataset } : null}
          placeholder="Search, e.g. wildfires, housing, hospital wait times"
          onChange={(o) => {
            const d = seen[o.value];
            if (d?.resources.length) {
              pick(d, d.resources[0]);
            }
          }}
        />
      </InlineField>
      {params.dataset && (
        <InlineField label="File" labelWidth={14} tooltip="Files marked queryable are read through the catalog's API">
          <Combobox
            id="ckan-resource"
            options={resourceOptions}
            value={params.resource ?? null}
            width={60}
            onChange={(o) => {
              const r = dataset?.resources.find((x) => x.id === o.value);
              if (dataset && r) {
                pick(dataset, r);
              }
            }}
          />
        </InlineField>
      )}
      {query.spec?.baseUrl && (
        <GenericEditor
          key={joinUrl(query.spec)}
          query={query}
          onChange={onChange}
          onRunQuery={onRunQuery}
          datasource={datasource}
          range={range}
          autoFetch
        />
      )}
    </Stack>
  );
}
