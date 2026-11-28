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

test('should show the form editor for the generic connector', async ({
  panelEditPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');
  await row.getByRole('combobox', { name: 'Connector' }).click();
  await page.getByRole('option', { name: /Generic HTTP\/JSON\/CSV/ }).click();
  await expect(row.getByRole('textbox', { name: 'URL' })).toBeVisible();
  await expect(row.getByRole('button', { name: 'Fetch sample' })).toBeDisabled();
  await row.getByRole('textbox', { name: 'URL' }).fill('http://127.0.0.1:9/data');
  await row.getByRole('button', { name: 'Fetch sample' }).click();
  // Internal addresses are refused by the backend's SSRF guard.
  await expect(row.getByText(/refusing to connect to 127\.0\.0\.1/)).toBeVisible();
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

test('should show table and dimension pickers for Statistics Canada', async ({
  panelEditPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');
  await row.getByRole('combobox', { name: 'Connector' }).click();
  await page.getByRole('option', { name: /Statistics Canada/ }).click();
  await expect(row.getByRole('combobox', { name: 'Table' })).toHaveValue(/Labour force characteristics/);
  // Dimensions come from the live table metadata.
  await expect(row.getByRole('combobox', { name: 'Geography' })).toBeVisible({ timeout: 30000 });
  await expect(row.getByText('14-10-0287-01')).toBeVisible();
});

test('should show series search for Bank of Canada', async ({ panelEditPage, readProvisionedDataSource, page }) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');
  await row.getByRole('combobox', { name: 'Connector' }).click();
  await page.getByRole('option', { name: /Bank of Canada/ }).click();
  await expect(row.getByRole('combobox', { name: 'Series' })).toBeVisible();
  await expect(row.getByText('FXUSDCAD')).toBeVisible();
});

test('should search a CKAN catalog', async ({ panelEditPage, readProvisionedDataSource, page }) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');
  await row.getByRole('combobox', { name: 'Connector' }).click();
  await page.getByRole('option', { name: /Open data catalogs/ }).click();
  await expect(row.getByRole('combobox', { name: 'Catalog' })).toHaveValue('Government of Canada');
  await row.getByRole('combobox', { name: 'Dataset' }).fill('wildfire');
  await expect(page.getByRole('option').first()).toBeVisible({ timeout: 30000 });
});

test('should show indicator and country pickers for the World Bank', async ({
  panelEditPage,
  readProvisionedDataSource,
  page,
}) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');
  await row.getByRole('combobox', { name: 'Connector' }).click();
  await page.getByRole('option', { name: /World Bank/ }).click();
  await expect(row.getByRole('combobox', { name: 'Indicator' })).toHaveValue('GDP per capita (current US$)');
  await expect(row.getByText('Canada')).toBeVisible({ timeout: 30000 });
});

test('should switch NASA datasets', async ({ panelEditPage, readProvisionedDataSource, page }) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');
  await row.getByRole('combobox', { name: 'Connector' }).click();
  await page.getByRole('option', { name: /^NASA/ }).click();
  await expect(row.getByRole('textbox', { name: 'Latitude' })).toHaveValue('45.42');
  await row.getByRole('radio', { name: 'Natural events (EONET)' }).click({ force: true });
  await expect(row.getByRole('combobox', { name: 'Categories' })).toBeVisible();
  await expect(row.getByRole('textbox', { name: 'Latitude' })).toBeHidden();
});

test('should show weather station and alert fields', async ({ panelEditPage, readProvisionedDataSource, page }) => {
  const ds = await readProvisionedDataSource({ fileName: 'datasources.yml' });
  await panelEditPage.datasource.set(ds.name);
  const row = panelEditPage.getQueryEditorRow('A');
  // The connector list is virtualized; type to bring the option into view.
  await row.getByRole('combobox', { name: 'Connector' }).fill('Service');
  await page.getByRole('option', { name: /US National Weather Service/ }).click();
  await expect(row.getByRole('textbox', { name: 'Station' })).toHaveValue('KNYC');
  await row.getByRole('radio', { name: 'Alerts' }).click({ force: true });
  await expect(row.getByRole('textbox', { name: 'Area' })).toBeVisible();

  // The connector list is virtualized; type to bring the option into view.
  await row.getByRole('combobox', { name: 'Connector' }).fill('Environment');
  await page.getByRole('option', { name: /Environment Canada weather/ }).click();
  await expect(row.getByRole('combobox', { name: 'Station' })).toHaveValue('Ottawa/Macdonald-Cartier Interna');
  await row.getByRole('radio', { name: 'Alerts' }).click({ force: true });
  await expect(row.getByRole('combobox', { name: 'Province' })).toBeVisible();
});
