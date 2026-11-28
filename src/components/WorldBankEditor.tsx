import React, { useEffect, useState } from 'react';
import { Combobox, ComboboxOption, InlineField, MultiCombobox, Stack } from '@grafana/ui';
import { DataSource } from '../datasource';
import { MyQuery } from '../types';

interface Props {
  query: MyQuery;
  onChange: (query: MyQuery) => void;
  onRunQuery: () => void;
  datasource: DataSource;
}

export function WorldBankEditor({ query, onChange, onRunQuery, datasource }: Props) {
  const params = query.params ?? {};
  const [countries, setCountries] = useState<Array<ComboboxOption<string>>>([]);

  useEffect(() => {
    let cancelled = false;
    datasource
      .getResource<Array<ComboboxOption<string>>>('worldbank/countries', undefined, { showErrorAlert: false })
      .then((opts) => {
        if (!cancelled) {
          setCountries(
            opts.map((o) => ({
              ...o,
              group: o.description === 'group' ? 'Regions and income groups' : 'Countries',
              description: o.description === 'group' ? o.value : `${o.value} · ${o.description}`,
            }))
          );
        }
      })
      .catch(() => undefined); // the picker still shows the saved codes
    return () => {
      cancelled = true;
    };
  }, [datasource]);

  const update = (next: Record<string, string>) => {
    onChange({ ...query, params: next });
    onRunQuery();
  };

  const searchIndicators = (q: string) =>
    datasource.getResource<Array<ComboboxOption<string>>>('worldbank/indicators', { q }, { showErrorAlert: false });

  const selected = (params.countries ?? '')
    .split(/[;,]/)
    .map((c) => c.trim())
    .filter(Boolean);
  const names = new Map(countries.map((c) => [c.value, c.label ?? c.value]));

  return (
    <Stack direction="column" gap={0}>
      <InlineField
        label="Indicator"
        labelWidth={14}
        grow
        tooltip="Search ~29,000 World Bank indicators by name or code (e.g. life expectancy, SP.POP.TOTL)."
      >
        <Combobox
          id="worldbank-indicator"
          options={searchIndicators}
          value={params.indicator ? { value: params.indicator, label: params.indicatorName || params.indicator } : null}
          placeholder="Search indicators, e.g. GDP per capita"
          onChange={(o) => update({ ...params, indicator: o.value, indicatorName: o.label ?? o.value })}
        />
      </InlineField>
      <InlineField
        label="Countries"
        labelWidth={14}
        grow
        tooltip="Countries, regions and income groups (e.g. World, European Union, Low income)."
      >
        <MultiCombobox
          id="worldbank-countries"
          options={countries}
          value={selected.map((v) => ({ value: v, label: names.get(v) ?? v }))}
          width="auto"
          minWidth={30}
          maxWidth={120}
          placeholder="Choose countries"
          onChange={(opts) => update({ ...params, countries: opts.map((o) => o.value).join(';') })}
        />
      </InlineField>
    </Stack>
  );
}
