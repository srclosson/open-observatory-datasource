import React, { useEffect, useState } from 'react';
import {
  Alert,
  Combobox,
  ComboboxOption,
  InlineField,
  Input,
  MultiCombobox,
  RadioButtonGroup,
  Stack,
  Text,
  TextLink,
} from '@grafana/ui';
import { DataSource } from '../datasource';
import { errorMessage } from '../genericSpec';
import { MyQuery, StatCanTable } from '../types';

interface Props {
  query: MyQuery;
  onChange: (query: MyQuery) => void;
  onRunQuery: () => void;
  datasource: DataSource;
}

const MODES = [
  { label: 'Table', value: 'table' },
  { label: 'Vector IDs', value: 'vectors' },
];

const DEFAULT_TABLE = '14100287';

/** Keeps the editor's own keys plus d<position> member selections. */
function withoutDimensions(params: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(params).filter(([k]) => !/^d\d+$/.test(k)));
}

export function StatCanEditor({ query, onChange, onRunQuery, datasource }: Props) {
  const params = query.params ?? {};
  const mode = params.vectors !== undefined ? 'vectors' : 'table';
  const table = params.table || DEFAULT_TABLE;
  // The last table loaded (or failed to load), so a stale result is never shown.
  const [result, setResult] = useState<{ table: string; meta?: StatCanTable; error?: string }>();

  useEffect(() => {
    if (mode !== 'table') {
      return;
    }
    let cancelled = false;
    datasource
      .getResource<StatCanTable>('statcan/table', { pid: table }, { showErrorAlert: false })
      .then((meta) => !cancelled && setResult({ table, meta }))
      .catch((e) => !cancelled && setResult({ table, error: errorMessage(e) }));
    return () => {
      cancelled = true;
    };
  }, [datasource, table, mode]);

  const update = (next: Record<string, string>) => {
    onChange({ ...query, params: next });
    onRunQuery();
  };

  const searchTables = (q: string) =>
    datasource.getResource<Array<ComboboxOption<string>>>('statcan/tables', { q }, { showErrorAlert: false });

  const current = result?.table === table ? result : undefined;
  const loaded = current?.meta;
  const error = current?.error;

  return (
    <Stack direction="column" gap={0}>
      <Stack gap={0}>
        <InlineField label="Mode" labelWidth={14}>
          <RadioButtonGroup
            options={MODES}
            value={mode}
            onChange={(m) => {
              const base = { ...params };
              delete base.vectors;
              update(m === 'vectors' ? { ...base, vectors: '' } : base);
            }}
          />
        </InlineField>
      </Stack>

      {mode === 'vectors' ? (
        <InlineField
          label="Vectors"
          labelWidth={14}
          grow
          tooltip="StatCan vector IDs, comma-separated (shown on each table page as e.g. v2062815). Runs when the field loses focus."
        >
          <Input
            id="statcan-vectors"
            value={params.vectors}
            placeholder="v2062815, v2062816"
            onChange={(e) => onChange({ ...query, params: { ...params, vectors: e.currentTarget.value } })}
            onBlur={onRunQuery}
          />
        </InlineField>
      ) : (
        <>
          <InlineField
            label="Table"
            labelWidth={14}
            grow
            tooltip="Search ~8,000 Statistics Canada tables by words in the title or by table number (14-10-0287-01)."
          >
            <Combobox
              id="statcan-table"
              options={searchTables}
              value={{ value: table, label: params.tableTitle || table }}
              onChange={(o) => update({ ...withoutDimensions(params), table: o.value, tableTitle: o.label ?? o.value })}
              placeholder="Search tables, e.g. unemployment, CPI, housing starts"
            />
          </InlineField>
          {error && (
            <Alert severity="error" title="Couldn't load this table" onRemove={() => setResult({ table })}>
              {error}
            </Alert>
          )}
          {loaded && (
            <>
              <Stack gap={1} alignItems="center">
                <Text color="secondary" variant="bodySmall">
                  {[loaded.number, loaded.frequency, `${loaded.start.slice(0, 4)}–${loaded.end.slice(0, 4)}`]
                    .filter(Boolean)
                    .join(' · ')}
                </Text>
                <TextLink
                  href={`https://www150.statcan.gc.ca/t1/tbl1/en/tv.action?pid=${loaded.productId}01`}
                  external
                  variant="bodySmall"
                >
                  Table on statcan.gc.ca
                </TextLink>
              </Stack>
              {loaded.dimensions.map((d) => {
                const key = `d${d.position}`;
                const selected = (params[key] || String(d.members[0]?.id ?? '')).split(',').filter(Boolean);
                return (
                  <InlineField
                    key={key}
                    label={d.name}
                    labelWidth={32}
                    tooltip={`Pick one or more; each combination is a series. ${d.members.length} members.`}
                  >
                    <MultiCombobox
                      id={`statcan-${key}`}
                      options={d.members.map((m) => ({
                        value: String(m.id),
                        label: m.name,
                        description: m.parent ? `in ${m.parent}` : undefined,
                      }))}
                      value={selected}
                      width="auto"
                      minWidth={24}
                      maxWidth={90}
                      onChange={(opts) => {
                        const next = { ...params };
                        if (opts.length) {
                          next[key] = opts.map((o) => o.value).join(',');
                        } else {
                          delete next[key];
                        }
                        update(next);
                      }}
                    />
                  </InlineField>
                );
              })}
            </>
          )}
        </>
      )}
    </Stack>
  );
}
