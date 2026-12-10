import React, { ChangeEvent } from 'react';
import { InlineField, SecretInput } from '@grafana/ui';
import { DataSourcePluginOptionsEditorProps } from '@grafana/data';
import { MyDataSourceOptions, MySecureJsonData } from '../types';

interface Props extends DataSourcePluginOptionsEditorProps<MyDataSourceOptions, MySecureJsonData> {}

export function ConfigEditor(props: Props) {
  const { onOptionsChange, options } = props;
  const { secureJsonFields, secureJsonData } = options;

  // Secure field (only sent to the backend)
  const onAPIKeyChange = (event: ChangeEvent<HTMLInputElement>) => {
    onOptionsChange({
      ...options,
      secureJsonData: {
        ...secureJsonData,
        apiKey: event.target.value,
      },
    });
  };

  const onResetAPIKey = () => {
    onOptionsChange({
      ...options,
      secureJsonFields: {
        ...options.secureJsonFields,
        apiKey: false,
      },
      secureJsonData: {
        ...options.secureJsonData,
        apiKey: '',
      },
    });
  };

  const onDataCommonsKeyChange = (event: ChangeEvent<HTMLInputElement>) => {
    onOptionsChange({
      ...options,
      secureJsonData: {
        ...secureJsonData,
        dataCommonsApiKey: event.target.value,
      },
    });
  };

  const onResetDataCommonsKey = () => {
    onOptionsChange({
      ...options,
      secureJsonFields: {
        ...options.secureJsonFields,
        dataCommonsApiKey: false,
      },
      secureJsonData: {
        ...options.secureJsonData,
        dataCommonsApiKey: '',
      },
    });
  };

  return (
    <>
      <InlineField
        label="Data Commons key"
        labelWidth={20}
        interactive
        tooltip="Paste the *Key* from apikeys.datacommons.org — not the Secret."
      >
        <SecretInput
          id="config-editor-datacommons-key"
          isConfigured={secureJsonFields.dataCommonsApiKey}
          value={secureJsonData?.dataCommonsApiKey}
          placeholder="Key from apikeys.datacommons.org"
          width={40}
          onReset={onResetDataCommonsKey}
          onChange={onDataCommonsKeyChange}
        />
      </InlineField>
      <InlineField
        label="Generic connector key"
        labelWidth={20}
        interactive
        tooltip="Only used by generic-connector specs that reference ${apiKey}."
      >
        <SecretInput
          id="config-editor-api-key"
          isConfigured={secureJsonFields.apiKey}
          value={secureJsonData?.apiKey}
          placeholder="Optional"
          width={40}
          onReset={onResetAPIKey}
          onChange={onAPIKeyChange}
        />
      </InlineField>
    </>
  );
}
