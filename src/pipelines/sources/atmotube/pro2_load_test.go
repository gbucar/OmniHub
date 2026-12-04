package atmotube

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"omnihub/pipelines/db"

	"github.com/jackc/pgx/v5/pgtype"
)

type recordingPRO2Store struct {
	locations    []db.CreateLocationParams
	observations []db.CreatePRO2ObservationsParams
}

func (s *recordingPRO2Store) CreateLocation(_ context.Context, arg db.CreateLocationParams) (int64, error) {
	s.locations = append(s.locations, arg)
	return 123, nil
}

func (s *recordingPRO2Store) CreatePRO2Observations(_ context.Context, arg db.CreatePRO2ObservationsParams) error {
	s.observations = append(s.observations, arg)
	return nil
}

func TestStorePRO2Measurement(t *testing.T) {
	fields := []struct {
		name, unit string
		value      float64
	}{
		{"altitude", "m", -11}, {"aqs", "1", 0}, {"battery", "%", 43}, {"charging", "1", 0},
		{"co2", "ppm", 415}, {"h", "%", 47.125}, {"lat", "°", 0}, {"lon", "°", -16.25},
		{"motion", "1", 1}, {"nox_index", "index", 25}, {"p", "hPa", 1007.25},
		{"pm05_num", "#/m³", 101}, {"pm1", "µg/m³", 1.1}, {"pm10", "µg/m³", 10.1},
		{"pm10_num", "#/m³", 104}, {"pm1_num", "#/m³", 102}, {"pm25", "µg/m³", 2.5},
		{"pm25_num", "#/m³", 103}, {"pm_size", "µm", 0.6}, {"position_error", "m", 10},
		{"recently_charged", "1", 0}, {"satellites_fixed", "count", 5}, {"satellites_in_view", "count", 14},
		{"snr0_19", "count", 2}, {"snr20_49", "count", 7}, {"snr50_99", "count", 3}, {"snr_avg", "dB-Hz", 42},
		{"t", "°C", 22.5}, {"voc", "ppm", 0.98}, {"voc_index", "index", 71},
	}
	ids := make(map[string]int64)
	values := make(map[int64]float64)
	units := make(map[string]string)
	for i, field := range fields {
		id := int64(i + 100)
		ids[field.name], values[id], units[field.name] = id, field.value, field.unit
	}
	streamUnits := make(map[string]string)
	for _, stream := range pro2Streams {
		streamUnits[stream.name] = stream.unit
	}
	if !reflect.DeepEqual(streamUnits, units) {
		t.Fatalf("stream units: got %v, want %v", streamUnits, units)
	}

	store := &recordingPRO2Store{}
	load := func(payload string) {
		t.Helper()
		var measurement pro2Measurement
		if err := json.Unmarshal([]byte(payload), &measurement); err != nil {
			t.Fatal(err)
		}
		if err := storePRO2Measurement(context.Background(), store, ids, measurement); err != nil {
			t.Fatal(err)
		}
	}
	load(`{"date":"2026-01-02T03:04:05.123+01:00", "altitude":-11,"aqs":0,"battery":43,"charging":false,
		"co2":415,"h":47.125,"lat":0,"lon":-16.25,"motion":true,"nox_index":25,"p":1007.25,"pm05_num":101,
		"pm1":1.1,"pm10":10.1,"pm10_num":104,"pm1_num":102,"pm25":2.5,"pm25_num":103,"pm_size":0.6,
		"position_error":10,"recently_charged":false,"satellites_fixed":5,"satellites_in_view":14,
		"snr0_19":2,"snr20_49":7,"snr50_99":3,"snr_avg":42,"t":22.5,"voc":0.98,"voc_index":71}`)
	load(`{"date":"2026-01-02T03:05:05Z","lat":null,"lon":0,"charging":null,"battery":0,"t":0,"motion":false,"snr_avg":null,"h":47}`)
	load(`{"date":"2026-01-02T03:06:05Z","lon":null}`)
	if !reflect.DeepEqual(store.locations, []db.CreateLocationParams{{Lon: -16.25, Lat: 0}}) {
		t.Fatalf("got locations %#v, want one from the coordinate pair", store.locations)
	}
	if len(store.observations) != 2 {
		t.Fatalf("expected one observation batch per non-empty measurement, got %d", len(store.observations))
	}
	checkValues := func(batch db.CreatePRO2ObservationsParams, want map[int64]float64) {
		t.Helper()
		if len(batch.StreamIds) != len(want) || len(batch.Results) != len(want) {
			t.Fatalf("wanted %d observations; got IDs %v and results %v", len(want), batch.StreamIds, batch.Results)
		}
		got := make(map[int64]float64)
		for i, id := range batch.StreamIds {
			got[id] = batch.Results[i]
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got stream values %v, want %v", got, want)
		}
	}
	first, second := store.observations[0], store.observations[1]
	checkValues(first, values)
	checkValues(second, map[int64]float64{ids["lon"]: 0, ids["battery"]: 0, ids["t"]: 0, ids["motion"]: 0, ids["h"]: 47})
	if first.LocationID != (pgtype.Int8{Int64: 123, Valid: true}) || second.LocationID.Valid {
		t.Fatalf("unexpected attached location IDs: %v, %v", first.LocationID, second.LocationID)
	}
	upper := time.Date(2026, 1, 2, 2, 4, 5, 123000000, time.UTC)
	pt := first.PhenomenonTime
	if !pt.Valid || !pt.Lower.Valid || !pt.Upper.Valid || pt.LowerType != pgtype.Inclusive || pt.UpperType != pgtype.Inclusive ||
		!pt.Upper.Time.Equal(upper) || !pt.Lower.Time.Equal(upper.Add(-time.Minute)) {
		t.Fatalf("unexpected phenomenon time: %#v", pt)
	}
}
