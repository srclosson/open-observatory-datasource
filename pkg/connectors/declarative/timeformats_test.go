package declarative_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
)

func TestParseTimestampGovernmentFormats(t *testing.T) {
	cases := []struct {
		v      interface{}
		format string
		want   string
	}{
		{"2024-01", "year-month", "2024-01-01"},
		{"2024/3", "year-month", "2024-03-01"},
		{202403.0, "year-month", "2024-03-01"},
		{"20240131", "yyyyMMdd", "2024-01-31"},
		{"31/01/2024", "dmy", "2024-01-31"},
		{"07-10-2010", "dmy", "2010-10-07"},
		{24032016.0, "dmy", "2016-03-24"},
		{2032016.0, "dmy", "2016-03-02"},
		{"2/9/2011", "mdy", "2011-02-09"},
		{"1/31/24", "mdy", "2024-01-31"},
		{"Oct-26", "month-name", "2026-10-01"},
		{"January 2020", "month-name", "2020-01-01"},
		{"janv. 2020", "month-name", "2020-01-01"},
		{"février 2021", "month-name", "2021-02-01"},
		{"2026-Oct", "month-name", "2026-10-01"},
		{"Jan 31, 2024", "month-name", "2024-01-31"},
		{"2024Q3", "quarter", "2024-07-01"},
		{"Q1 2024", "quarter", "2024-01-01"},
		{"2024-T2", "quarter", "2024-04-01"},
		{"2025/2026", "fiscal-year", "2025-04-01"},
		{"2024-25", "fiscal-year", "2024-04-01"},
		{"1999-00", "fiscal-year", "1999-04-01"},
		{"2024/01/31", "date", "2024-01-31"},
		{"2024-01-31 13:45:00", "date-iso", "2024-01-31"},
	}
	for _, c := range cases {
		got, err := declarative.ParseTimestamp(c.v, c.format)
		require.NoError(t, err, "%v as %s", c.v, c.format)
		assert.Equal(t, c.want, got.Format("2006-01-02"), "%v as %s", c.v, c.format)
	}
	for _, c := range []struct {
		v      interface{}
		format string
	}{{"2024-13", "year-month"}, {"31/02/2024", "dmy"}, {"2024-26", "fiscal-year"}, {"Octopus 2024", "month-name"}, {"2024Q5", "quarter"}} {
		_, err := declarative.ParseTimestamp(c.v, c.format)
		assert.Error(t, err, "%v as %s", c.v, c.format)
	}
}

func TestParseNumberSpreadsheetStyles(t *testing.T) {
	for in, want := range map[string]float64{"1,234.5": 1234.5, "1 234,5": 1234.5, "1 234": 1234, "12.5%": 12.5, "$1,200": 1200, "-3,5": -3.5, "9.488": 9.488} {
		got, ok := declarative.ParseNumber(in)
		require.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"x", "", "n/a", "NaN", "1,23,4"} {
		_, ok := declarative.ParseNumber(in)
		assert.False(t, ok, in)
	}
}

// Columns seen in Canadian catalog files that detection used to miss.
func TestDetectRealCatalogTimeColumns(t *testing.T) {
	csv := "Fiscal Year,date(mmm-yy),ANNEE,Approval_Date,Date,YM,Total Area Burned (ha)\n" +
		"Exercice,Mois,Année,Date,Date,YM,Superficie totale brûlée (ha)\n" // a French header row as data
	for i := 0; i < 12; i++ {
		csv += []string{"2015/2016", "2016/2017", "2017/2018", "2018/2019"}[i%4] + "," +
			[]string{"Oct-26", "Nov-26", "Dec-26"}[i%3] + "," +
			"2021,05032016," + []string{"07-10-2010", "15-10-2010", "02-11-2010"}[i%3] + ",2024-0" + string(rune('1'+i%9)) + ",9.488\n"
	}
	det, err := declarative.Detect("csv", []byte(csv))
	require.NoError(t, err)
	got := map[string]declarative.DetectedField{}
	for _, f := range det.Candidates[0].Fields {
		got[f.Path] = f
	}
	for path, format := range map[string]string{
		"Fiscal Year": "fiscal-year", "date(mmm-yy)": "month-name", "ANNEE": "year",
		"Approval_Date": "dmy", "Date": "dmy", "YM": "year-month",
	} {
		assert.Equal(t, "time", got[path].Kind, path)
		assert.Equal(t, format, got[path].TimeFormat, path)
	}
	assert.Equal(t, "number", got["Total Area Burned (ha)"].Kind, "one text row doesn't hide a numeric column")
	assert.Equal(t, 0.92, got["Date"].Formats["dmy"])
	assert.Equal(t, "Date", got["Date"].Misses["dmy"])
	assert.Equal(t, "day/month order is ambiguous in the sample; check the time format", got["Approval_Date"].Note)
	assert.Empty(t, got["Date"].Note, "a day above 12 settles it")
}

func TestDetectMarksTimeNamedFieldsItCannotRead(t *testing.T) {
	det, err := declarative.Detect("json", []byte(`[{"period": "spring", "v": 1}, {"period": "fall", "v": 2}]`))
	require.NoError(t, err)
	f := det.Candidates[0].Fields[0]
	assert.Equal(t, "string", f.Kind)
	assert.True(t, f.MaybeTime)
}

func TestNormalizeSkipsRowsWithUnreadableTimes(t *testing.T) {
	items := []interface{}{map[string]interface{}{"d": "Date", "v": "Superficie"}}
	for i := 1; i <= 10; i++ {
		v := "9.488"
		if i == 2 {
			v = "x" // suppressed
		}
		items = append(items, map[string]interface{}{"d": fmt.Sprintf("%02d-10-2010", i), "v": v})
	}
	doc := map[string]interface{}{"items": items}
	spec := &declarative.Spec{Name: "x", Response: declarative.ResponseSpec{
		List: "items[*]", Timestamp: declarative.FieldSpec{Path: "d", Format: "dmy"}, Value: declarative.FieldSpec{Path: "v"},
	}}
	frames, err := declarative.NormalizeJSON(spec, doc)
	require.NoError(t, err)
	require.Equal(t, 10, frames[0].Rows())
	v, ok := frames[0].Fields[1].ConcreteAt(0)
	require.True(t, ok)
	assert.Equal(t, 9.488, v)
	assert.True(t, frames[0].Fields[1].NilAt(1), "suppressed value becomes null")
	assert.Contains(t, frames[0].Meta.Notices[0].Text, "Skipped 1 of 11 rows")

	spec.Response.Timestamp.Format = "quarter"
	_, err = declarative.NormalizeJSON(spec, doc)
	assert.ErrorContains(t, err, `no row's time could be read with format "quarter"`)
}
