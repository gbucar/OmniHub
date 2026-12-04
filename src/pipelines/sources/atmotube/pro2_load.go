package atmotube

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"omnihub/pipelines/db"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type pro2Stream struct {
	name, unit, description string
	read                    func(*pro2Measurement) (float64, bool)
}

var pro2Streams = []pro2Stream{
	{"altitude", "m", "Altitude above mean sea level", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.Altitude) }},
	{"aqs", "1", "Air quality score", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.AQS) }},
	{"battery", "%", "Battery level", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.Battery) }},
	{"charging", "1", "Charging status (0/1)", func(m *pro2Measurement) (float64, bool) { return pro2Flag(m.Charging) }},
	{"co2", "ppm", "CO₂ concentration", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.CO2) }},
	{"h", "%", "Humidity", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.Humidity) }},
	{"lat", "°", "Latitude", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.Lat) }},
	{"lon", "°", "Longitude", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.Lon) }},
	{"motion", "1", "Motion status (0/1)", func(m *pro2Measurement) (float64, bool) { return pro2Flag(m.Motion) }},
	{"nox_index", "index", "NOx index", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.NOxIndex) }},
	{"p", "hPa", "Atmospheric pressure", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.Pressure) }},
	{"pm05_num", "#/m³", "Particle count ≥0.5 µm", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.PM05Num) }},
	{"pm1", "µg/m³", "PM1 mass concentration", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.PM1) }},
	{"pm10", "µg/m³", "PM10 mass concentration", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.PM10) }},
	{"pm10_num", "#/m³", "Particle count ≥10 µm", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.PM10Num) }},
	{"pm1_num", "#/m³", "Particle count ≥1 µm", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.PM1Num) }},
	{"pm25", "µg/m³", "PM2.5 mass concentration", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.PM25) }},
	{"pm25_num", "#/m³", "Particle count ≥2.5 µm", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.PM25Num) }},
	{"pm_size", "µm", "Estimated mean particle diameter", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.PMSize) }},
	{"position_error", "m", "Position error", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.PositionError) }},
	{"recently_charged", "1", "Recently charged status (0/1)", func(m *pro2Measurement) (float64, bool) { return pro2Flag(m.RecentlyCharged) }},
	{"satellites_fixed", "count", "Satellites fixed", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.SatellitesFixed) }},
	{"satellites_in_view", "count", "Satellites in view", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.SatellitesInView) }},
	{"snr0_19", "count", "Satellites with SNR 0–19 dB-Hz", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.SNR0To19) }},
	{"snr20_49", "count", "Satellites with SNR 20–49 dB-Hz", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.SNR20To49) }},
	{"snr50_99", "count", "Satellites with SNR 50–99 dB-Hz", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.SNR50To99) }},
	{"snr_avg", "dB-Hz", "Average GPS satellite SNR", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.SNRAvg) }},
	{"t", "°C", "Temperature", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.Temperature) }},
	{"voc", "ppm", "VOC concentration", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.VOC) }},
	{"voc_index", "index", "VOC index", func(m *pro2Measurement) (float64, bool) { return pro2Number(m.VOCIndex) }},
}

func pro2Number[T int64 | float64](v *T) (float64, bool) {
	if v == nil {
		return 0, false
	}
	return float64(*v), true
}

func pro2Flag(v *bool) (float64, bool) {
	if v == nil {
		return 0, false
	}
	if *v {
		return 1, true
	}
	return 0, true
}

// IngestPRO2 fetches and commits one page at a time. Previously committed pages
// can be replayed safely if a later page fails.
func IngestPRO2(ctx context.Context, client *http.Client, device db.ListAtmotubePRO2Row, start, end time.Time, queries *db.Queries, conn *pgx.Conn) error {
	var streamIDs map[string]int64
	return walkPRO2Pages(ctx, client, device.AtmotubeID, device.ApiKey, start, end, func(page []pro2Measurement) error {
		if len(page) == 0 {
			return nil
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return pro2DBError("begin page transaction", err)
		}
		defer tx.Rollback(ctx)
		q := queries.WithTx(tx)
		if streamIDs == nil {
			streamIDs, err = ensurePRO2Streams(ctx, q, device.SensorID)
			if err != nil {
				return err
			}
		}
		for _, measurement := range page {
			if err := storePRO2Measurement(ctx, q, streamIDs, measurement); err != nil {
				return err
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return pro2DBError("commit measurement page", err)
		}
		return nil
	})
}

func ensurePRO2Streams(ctx context.Context, q *db.Queries, sensorID int64) (map[string]int64, error) {
	sensor := pgtype.Int8{Int64: sensorID, Valid: true}
	lookup := func() (map[string]int64, error) {
		rows, err := q.GetDataStreams(ctx, sensor)
		if err != nil {
			return nil, pro2DBError("list data streams", err)
		}
		ids := make(map[string]int64, len(rows))
		for _, row := range rows {
			if row.Name.Valid {
				ids[row.Name.String] = row.ID
			}
		}
		return ids, nil
	}
	ids, err := lookup()
	if err != nil {
		return nil, err
	}
	created := false
	for _, stream := range pro2Streams {
		if _, ok := ids[stream.name]; ok {
			continue
		}
		if err := q.EnsurePRO2DataStream(ctx, db.EnsurePRO2DataStreamParams{
			SensorID:          sensor,
			Name:              pgtype.Text{String: stream.name, Valid: true},
			Description:       pgtype.Text{String: stream.description, Valid: true},
			UnitOfMeasurement: pgtype.Text{String: stream.unit, Valid: true},
		}); err != nil {
			return nil, pro2DBError("ensure data stream", err)
		}
		created = true
	}
	if created {
		return lookup()
	}
	return ids, nil
}

type pro2MeasurementStore interface {
	CreateLocation(context.Context, db.CreateLocationParams) (int64, error)
	CreatePRO2Observations(context.Context, db.CreatePRO2ObservationsParams) error
}

func storePRO2Measurement(ctx context.Context, store pro2MeasurementStore, streamIDs map[string]int64, m pro2Measurement) error {
	arg := db.CreatePRO2ObservationsParams{
		StreamIds: make([]int64, 0, len(pro2Streams)),
		Results:   make([]float64, 0, len(pro2Streams)),
	}
	for _, stream := range pro2Streams {
		if value, present := stream.read(&m); present {
			id, ok := streamIDs[stream.name]
			if !ok {
				return fmt.Errorf("missing PRO 2 data stream %s", stream.name)
			}
			arg.StreamIds = append(arg.StreamIds, id)
			arg.Results = append(arg.Results, value)
		}
	}
	if len(arg.StreamIds) == 0 {
		return nil
	}
	if m.Lat != nil && m.Lon != nil {
		id, err := store.CreateLocation(ctx, db.CreateLocationParams{Lat: *m.Lat, Lon: *m.Lon})
		if err != nil {
			return pro2DBError("store GPS location", err)
		}
		arg.LocationID = pgtype.Int8{Int64: id, Valid: true}
	}
	// Use the same one-minute phenomenon range convention as the original Atmotube PRO.
	arg.PhenomenonTime = pgtype.Range[pgtype.Timestamptz]{
		Lower:     pgtype.Timestamptz{Time: m.Date.Add(-time.Minute), Valid: true},
		Upper:     pgtype.Timestamptz{Time: m.Date, Valid: true},
		LowerType: pgtype.Inclusive,
		UpperType: pgtype.Inclusive,
		Valid:     true,
	}
	if err := store.CreatePRO2Observations(ctx, arg); err != nil {
		return pro2DBError("store observations", err)
	}
	return nil
}

func pro2DBError(operation string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return fmt.Errorf("could not %s (SQLSTATE %s)", operation, pgErr.Code)
	}
	return fmt.Errorf("could not %s", operation)
}
