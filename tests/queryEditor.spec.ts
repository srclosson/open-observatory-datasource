import { test, expect } from '@grafana/plugin-e2e';

test('smoke: should render the connector picker with USGS by default', async ({
  panelEditPage,
  readProvisionedDataSource,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');
  await expect(row.getByRole('combobox', { name: 'Connector' })).toBeVisible();
  await expect(row.getByRole('combobox', { name: 'Magnitude' })).toBeVisible();
});

test('should trigger a new query when the magnitude changes', async ({
  panelEditPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const queryReq = panelEditPage.waitForQueryDataRequest();
  await panelEditPage.getQueryEditorRow('A').getByRole('combobox', { name: 'Magnitude' }).click();
  await page.getByRole('option', { name: 'M4.5+' }).click();
  await expect(await queryReq).toBeTruthy();
});

test('should show the spec editor for the generic connector', async ({
  panelEditPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');
  await row.getByRole('combobox', { name: 'Connector' }).click();
  await page.getByRole('option', { name: /Generic HTTP\/JSON\/CSV/ }).click();
  await expect(row.getByRole('textbox', { name: 'Spec (YAML)' })).toBeVisible();
  await expect(row.getByRole('combobox', { name: 'Magnitude' })).toBeHidden();
});

test('should show variable and places fields for Data Commons', async ({
  panelEditPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');
  await row.getByRole('combobox', { name: 'Connector' }).click();
  await page.getByRole('option', { name: /Google Data Commons/ }).click();
  await expect(row.getByRole('combobox', { name: 'Variable' })).toBeVisible();
  await expect(row.getByRole('textbox', { name: 'Places' })).toHaveValue('country/USA, country/IND, country/CHN');
});
