import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { DataCommonsEditor } from './DataCommonsEditor';
import { DataSource } from '../datasource';
import { MyQuery } from '../types';

// Leaflet needs a real browser; the map is not under test here.
jest.mock('./PlacePicker', () => ({
  PlaceMap: () => null,
  DataCommonsPlaceAdd: () => null,
  usePlaceSearch: () => ({ search: async () => [], lookup: () => undefined }),
}));

const datasource = {
  getResource: jest.fn(async (path: string) =>
    path === 'datacommons/topic' ? { id: 'dc/g/Root', name: '', groups: [], measures: [], filtered: true } : []
  ),
} as unknown as DataSource;

const query = (params: Record<string, string>): MyQuery => ({ refId: 'A', connectorId: 'datacommons', params });

describe('DataCommonsEditor', () => {
  it('opening Advanced keeps the tree choice as raw places', async () => {
    const onChange = jest.fn();
    await act(async () => {
      render(
        <DataCommonsEditor
          query={query({ place: 'Earth', place_name: 'World', each: 'Country', variable: 'Count_Person' })}
          onChange={onChange}
          onRunQuery={jest.fn()}
          datasource={datasource}
        />
      );
    });
    fireEvent.click(screen.getByRole('button', { name: /Advanced/ }));
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        params: expect.objectContaining({ places: 'Earth<-containedInPlace+{typeOf:Country}', variable: 'Count_Person' }),
      })
    );
  });

  it('a query using Advanced places does not claim to be World in Browse', async () => {
    await act(async () => {
      render(
        <DataCommonsEditor
          query={query({ places: 'country/USA', variable: 'Count_Person' })}
          onChange={jest.fn()}
          onRunQuery={jest.fn()}
          datasource={datasource}
        />
      );
    });
    fireEvent.click(screen.getByRole('button', { name: /Browse/ }));
    expect(screen.getByPlaceholderText('Using Advanced places: country/USA')).toBeInTheDocument();
  });
});
