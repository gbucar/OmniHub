package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"omnihub/pipelines/db"
	"omnihub/pipelines/sources/atmotube"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var client = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
		MaxConnsPerHost:     10,
		TLSHandshakeTimeout: 10 * time.Second,
	},
}

func LogDB(name string, message string, queries *db.Queries, ctx context.Context) {
	value, _ := json.Marshal(map[string]string{"message": message})
	queries.ExecutionLog(ctx, db.ExecutionLogParams{
		Name: name,
		Datetime: pgtype.Timestamptz{
			Time:  time.Now(),
			Valid: true,
		},
		Value: value,
	})

}

func execute(connectionString string, ctx context.Context) {
	conn, err := pgx.Connect(ctx, connectionString)

	if err != nil {
		panic(err)
	}

	defer conn.Close(ctx)

	pollAtmotubes(ctx, db.New(conn), conn)
}

func pollAtmotubes(ctx context.Context, queries *db.Queries, conn *pgx.Conn) {
	LogDB("EXECUTION_STARTED", "Execution started", queries, ctx)
	runAtmotubePRO(ctx, queries, conn)
	runAtmotubePRO2(ctx, queries, conn)
	LogDB("EXECUTION_ENDED", "", queries, ctx)
}

func runAtmotubePRO(ctx context.Context, queries *db.Queries, conn *pgx.Conn) {
	atmotubes, err := queries.ListAtmotubes(ctx)
	if err != nil {
		const message = "Couldn't list configured Atmotube PRO devices"
		log.Print(message)
		LogDB("DB_ERROR", message, queries, ctx)
		return
	}

	fmt.Printf("Fetched %d configured Atmotube PRO devices\n", len(atmotubes))

	for _, atmotubeDevice := range atmotubes {
		fmt.Printf("Working on Atmotube PRO sensor %d\n", atmotubeDevice.SensorID)

		endTime := time.Now()
		startTime := endTime.AddDate(0, 0, -6)

		extracted, err := atmotube.Extract(ctx, client, atmotubeDevice.AtmotubeID, atmotubeDevice.ApiKey, startTime, endTime)
		if err != nil {
			message := fmt.Sprintf("Atmotube PRO sensor %d: couldn't extract measurements: %v", atmotubeDevice.SensorID, err)
			log.Print(message)
			LogDB("ERROR", message, queries, ctx)
			continue
		}

		if err := atmotube.Load(atmotubeDevice, extracted, ctx, queries, conn); err != nil {
			message := fmt.Sprintf("Atmotube PRO sensor %d: couldn't load measurements", atmotubeDevice.SensorID)
			log.Print(message)
			LogDB("ERROR", message, queries, ctx)
		}
	}
}

func runAtmotubePRO2(ctx context.Context, queries *db.Queries, conn *pgx.Conn) {
	devices, err := queries.ListAtmotubePRO2(ctx)
	if err != nil {
		const message = "Couldn't list configured Atmotube PRO 2 devices"
		log.Print(message)
		LogDB("DB_ERROR", message, queries, ctx)
		return
	}
	end := time.Now().UTC()
	start := end.AddDate(0, 0, -6)
	for _, device := range devices {
		if err := atmotube.IngestPRO2(ctx, client, device, start, end, queries, conn); err != nil {
			message := fmt.Sprintf("Atmotube PRO 2 sensor %d: %v", device.SensorID, err)
			log.Print(message)
			LogDB("ERROR", message, queries, ctx)
		}
	}
}

func main() {

	connectionString := os.Getenv("PIPELINE_CONNECTION_STRING")
	ctx := context.Background()

	time.Sleep(10 * time.Minute)

	for true {
		execute(connectionString, ctx)
		time.Sleep(time.Hour * 1)
	}

}
